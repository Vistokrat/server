// Run against an isolated, empty table service with its public root.
// No player credential, seat token or invitation is written to disk.
import '../../mobile/lib/online_player.dart';
import '../../mobile/lib/online_api.dart';
import 'cli_client.dart';

class _Local implements OnlineStore {
  String? value;
  @override
  Future<String?> read() async => value;
  @override
  Future<void> save(String? text) async { value = text; }
}

void check(bool value, String test) {
  if (!value) throw StateError(test);
}

Future<void> denied(String reason, Future<void> Function() call) async {
  try {
    await call();
  } on OnlineError catch (e) {
    if (e.code == reason) return;
    throw StateError('Expected $reason, got ${e.code}');
  }
  throw StateError('Unexpected acceptance of $reason');
}

Future<void> main() async {
  final clients = <OnlineApi>[];
  OnlinePlayer player([OnlineStore? store]) {
    final api = testOnlineClient(store: _Local());
    clients.add(api);
    return OnlinePlayer(api, store ?? _Local());
  }
  try {
    final profile = _Local();
    final host = player(profile);
    final first = (await host.refresh(nick:'Atlas'))!;
    check((await host.refresh(nick:'Orion'))!.id == first.id, 'rename');
    await host.create(6, 2, []);
    final revoked = await host.api.invitation();
    await host.api.revokeInvites();
    final guest = player();
    await denied('expired_invite', () => guest.join(invite: revoked));
    final ticket = await host.api.invitation();
    await guest.join(invite:ticket);
    final another = player();
    await denied('expired_invite', () => another.join(invite:ticket));
    check((await host.api.lobby())['members']==2, 'extra seat');
    final seats = [host,guest,another,player(),player(),player()];
    for (final p in seats.skip(2)) {
      await p.join(room:host.api.code);
    }
    await denied('full', () => player().join(room: host.api.code));
    final resumed = player(profile);
    await resumed.recover();
    check(resumed.api.seat==0 && resumed.api.code==host.api.code,'resume');
    for (final p in seats) {
      final lobby = await p.api.lobby();
      check(lobby['members']==6 && lobby['players'][0]['id']==first.id &&
          lobby['names'][0]=='Orion', 'roster');
      final v = await p.api.view();
      check(v['state']['viewer']==p.api.seat && v['rated']==false, 'viewer');
    }
    print('PASS six Dart clients, rename, recovery, revoked/reused link and full table');
    final queued = player();
    await queued.start(3,false);
    await queued.poll();
    check(queued.searching,'waiting');
    await queued.poll(cancel:true);
    check(!queued.searching && !queued.api.connected,'cancellation');
    final trio = [queued,player(),player()];
    for(final p in trio) {
      await p.start(3,false);
      await p.poll();
    }
    for(final p in trio) {
      if(p.searching) await p.poll();
      await p.api.lobby();
      check((await p.api.view())['rated']==true,'rated table');
    }
    check(trio.map((p)=>p.api.code).toSet().length==1,'one table');
    print('PASS cancellation and rated human match');
    final solo = player();
    await solo.create(3, 1, [-1,3]);
    await solo.api.lobby();
    var finished = false;
    for (var i=0;i<500;i++) {
      final v = await solo.api.view();
      check(v['rated']==false && v['levels'].join(',')=='0,3','bot levels');
      final state = v['state'];
      if (state['closed']==true) {
        final score = (await solo.refresh())!;
        check(score.practice.played==1 && score.ranked.played==0 &&
            score.friendly.played==0,'rating category');
        await solo.api.view();
        check((await solo.refresh())!.practice.played==1,'idempotent');
        finished=true;
        print('PASS mixed bot levels, complete game, $i decisions and unique practice result');
        break;
      }
      final game = state['game'];
      if(game == null) {
        await solo.api.next(v['rev']);
      } else {
        final actions = (game['actions'] as List).where((a)=>a['id']!='claim');
        final act = actions.firstWhere((a)=>a['id']=='pass',orElse:()=>actions.first);
        await solo.api.act(v['rev'],act['id']);
      }
    }
    check(finished,'game did not close');
  } on OnlineError catch(e) {
    throw StateError(e.code);
  } finally {
    for(final api in clients) { api.close(); }
  }
}
