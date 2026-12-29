// Runs in Dart VM with the same HTTPS transport and validators as the app.
// Use a fresh loopback server and the public root from build-client.ps1.
import 'dart:convert';
import '../../mobile/lib/online_api.dart';
import 'cli_client.dart';

void check(bool condition, String reason) {
  if (!condition) throw StateError(reason);
}

Future<void> refuse(Future<void> Function() task, String reason) async {
  try {
    await task();
  } on OnlineError catch (e) {
    check(e.code == reason, 'Expected $reason, got ${e.code}');
    return;
  }
  throw StateError('Expected refusal $reason');
}

Future<void> playCards(int seats) async {
  final players = List.generate(seats, (_) => testOnlineClient());
  try {
    final host = players.first;
    await host.create(seats, 1);
    for (final guest in players.skip(1)) {
      await guest.join(host.code);
    }
    for (final player in players) {
      await player.lobby();
    }
    final decisions = seats == 2
        ? ['bid:1', 'pass', 'take', 'pair', 'order:1', 'whist']
        : ['pass', 'pass', 'pass'];
    for (var id in decisions) {
      final table = (await host.view())['state'];
      final player = players[table['game']['actor']];
      final view = await player.view();
      if (id == 'pair') {
        final hand = view['state']['game']['hand'] as List;
        id = 'discard:${hand[0]}:${hand[1]}';
      }
      await player.act(view['rev'],id);
    }
    for (var move = 0; move < 30; move++) {
      final table = (await host.view())['state'];
      final player = players[table['game']['actor']];
      final view = await player.view();
      final g = view['state']['game'];
      check(g['phase'] == 'play', 'Expected card turn for $seats');
      if (move == 0 && seats == 2) check(g['playing'] == 2, 'No dummy');
      if (move == 3 && seats > 2) check(g['last'].length == 4, 'No pass indicator');
      final card = (g['actions'] as List).firstWhere((a) => a['card'] is int);
      await player.act(view['rev'],card['id']);
    }
    final table = (await host.view())['state'];
    check(table['game'] == null && table['audited'] == true, 'Expected settlement');
    for (final player in players.skip(1)) {
      final seat = (await player.view())['state'];
      check(seat['ledger'].toString() == table['ledger'].toString(), 'Diverging ledger');
    }
    print('HTTPS $seats seats: 10 tricks, matching ledger');
  } finally {
    for (final player in players) {
      player.close();
    }
  }
}

class _MemoryStore implements OnlineStore {
  String? saved;
  @override
  Future<String?> read() async => saved;
  @override
  Future<void> save(String? value) async => saved = value;
}

Future<void> votesAndReturn() async {
  final stores = List.generate(6, (_) => _MemoryStore());
  final players = List.generate(6, (i) => testOnlineClient(store: stores[i]));
  Future<Map<String,dynamic>> read(int i) async => (await players[i].view())['state'];
  Future<String> offer(int i, String kind, [List<int>? tricks]) async {
    final state = await read(i);
    await players[i].propose(state['_rev'],state['_control']['generation'],kind,tricks: tricks);
    return (await read(i))['_control']['vote']['id'];
  }
  try {
    await players.first.create(6,10);
    for (final guest in players.skip(1)) {
      await guest.join(players.first.code);
    }
    for (final i in [0,1]) {
      final before = await read(i);
      players[i].close();
      players[i]=testOnlineClient(store:stores[i]);
      await players[i].restore();
      await players[i].lobby();
      check(players[i].seat==i && jsonEncode(await read(i))==jsonEncode(before),'Changed on restore');
      final keys = (jsonDecode(stores[i].saved!) as Map).keys;
      check(keys.length==4 && keys.every({'seat','token','room','root'}.contains),'Unexpected stored data');
    }
    final rejected=await offer(5,'pause');
    await players[0].vote(1,rejected,true);
    await refuse(()=>players[0].vote(1,rejected,true),'already_voted');
    for(final i in [1,2,3]) {
      await players[i].vote(1,rejected,false);
    }
    final refreshed=await read(5);
    check(refreshed['_control']['used']==false && refreshed['_control']['vote']==null,'Quota lost');
    for (var move=0; move<9; move++) {
      final actor=(await read(0))['game']['actor'] as int;
      final mine=await read(actor);
      final String id=move<3 ? 'pass' : (mine['game']['actions'] as List)
          .firstWhere((a)=>a['card'] is int)['id'];
      await players[actor].act(mine['_rev'],id);
    }
    final game=await read(0);
    final actor=game['game']['actor'] as int;
    final totals=List<int>.from(game['game']['tricks']);
    totals[actor]+=10-totals.reduce((a,b)=>a+b);
    final round=await offer(actor,'round',totals);
    for(var i=0;i<6;i++) {
      if(i!=actor) await players[i].vote(game['_rev'],round,true);
    }
    final scored=await read(0);
    check(scored['game']==null && scored['closed']==false,'Agreed score unavailable');
    await players[0].next(scored['_rev']);
    final end=await offer(5,'end');
    final rev=(await read(5))['_rev'] as int;
    for(final c in players.take(5)) {
      await c.vote(rev,end,true);
    }
    for(var i=0;i<6;i++){
      final result=await read(i);
      check(result['closed']==true && result['game']==null &&
          jsonEncode(result['ledger'])==jsonEncode(scored['ledger']) &&
          jsonEncode(result['balances'])==jsonEncode(scored['balances']),'Unfinished deal was charged');
      await players[i].forget();
      check(stores[i].saved==null,'Exit retained a seat');
    }
    print('HTTPS six clients: restore, duplicate refusal, declined pause, agreed round and early close OK');
  } finally {
    for(final c in players) {
      c.close();
    }
  }
}

Future<void> main(List<String> args) async {
  if (args.length == 1 && args.single == '--wrong-root') {
    final guest = testOnlineClient();
    try {
      await refuse(() => guest.join('123456'), 'certificate');
      check(!guest.connected, 'Untrusted server admitted a guest');
      print('HTTPS Flutter API: wrong CA refused before admission');
    } finally {
      guest.close();
    }
    return;
  }
  check(args.isEmpty, 'Unexpected test option');
  final clients = List.generate(7, (i) =>
      i == 1 ? testOnlineClient(engine: '0.1.0') : testOnlineClient());
  try {
    final host = clients.first;
    await host.create(6, 1);
    final code = host.code;
    check(code.length == 6, 'Invitation length');
    check(host.compatibility?.serverEngine == '0.1.1' &&
        host.compatibility?.recommended == false, 'Unexpected server version');
    final incompatible = testOnlineClient(rules: 2);
    try {
      await refuse(() => incompatible.join(code), 'rules_mismatch');
      check(!incompatible.connected && (await host.lobby())['members'] == 1,
          'Version mismatch occupied a seat');
    } finally {
      incompatible.close();
    }
    await refuse(() => clients.last.join('x'), 'unknown_room');
    for (final guest in clients.skip(1).take(5)) {
      await guest.join(code);
    }
    check(clients[1].compatibility?.recommended == true,
        'Older compatible client never received an update recommendation');
    print('HTTPS v2: mixed engine declarations accepted, incompatible rules refused');
    await refuse(() => clients.last.join(code), 'full');
    for (final c in clients.take(6)) {
      final status = await c.lobby();
      check(status['members'] == 6 && status['target'] == 1, 'Wrong lobby');
    }
    Future<Map<String, dynamic>> read() async => (await host.view())['state'];
    final initial = await read();
    final actor = initial['game']['actor'] as int;
    await refuse(() => clients[(actor + 1) % 6].act(1, 'pass'), 'wrong_turn');
    final seq = ['bid:0', 'pass', 'pass', 'take', 'pair', 'order:0', 'pass', 'pass'];
    for (var id in seq) {
      final s = await read();
      final player = clients[s['game']['actor']];
      final view = await player.view();
      final hand = view['state']['game']['hand'] as List;
      if (id == 'pair') {
        check(hand.length == 12, 'Missing cards');
        id = 'discard:${hand[0]}:${hand[1]}';
      }
      await player.act(view['rev'],id);
      await refuse(() => player.act(view['rev'],id), 'stale_revision');
    }
    final end = await read();
    check(end['game'] == null && end['_rev'] == 9, 'No settlement');
    final active = end['active'];
    check(active is List && active.length == 3, 'Bad rotation');
    for (final c in clients.take(6)) {
      final state = (await c.view())['state'];
      check(state['seat'] == c.seat && state['balances'].toString() == end['balances'].toString(),
          'Inconsistent score');
    }
    print('HTTPS Flutter API: six players, 8 accepted actions, replay refusals and settlement OK');
  } finally {
    for (final c in clients) {
      c.close();
    }
  }
  for (final seats in [2,3,4,5,6]) {
    await playCards(seats);
  }
  await votesAndReturn();
}
