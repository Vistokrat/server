// Optional wall-clock verification against the local HTTPS Compose service.
import 'dart:convert';
import 'dart:io';
import 'cli_client.dart';
import 'check_client.dart' show check, refuse;

Future<void> main() async {
  final clients = List.generate(6, (_) => testOnlineClient());
  Future<Map<String, dynamic>> control(int i) async =>
      (await clients[i].view())['state']['_control'];
  Future<String> propose(int i) async {
    final c = await control(i);
    await clients[i].propose(1, c['generation'], 'pause');
    return (await control(i))['vote']['id'];
  }
  try {
    await clients.first.create(6, 10);
    for (final guest in clients.skip(1)) {
      await guest.join(clients.first.code);
    }
    final first = (await clients.first.view())['state'];
    final actor = first['game']['actor'] as int;
    final id = await propose(0);
    for (final i in [1, 2]) {
      await clients[i].vote(1, id, true);
    }
    final tie = await control(3);
    check(tie['vote']['yes'] == 3 && tie['pausedMs'] == 0, 'Tie started the pause');
    await refuse(() => clients[2].vote(1, id, true), 'already_voted');
    await refuse(() => clients[actor].act(1, 'pass'), 'voting');
    final elapsed = Stopwatch()..start();
    await clients[3].vote(1, id, true);
    final paused = await Future.wait(List.generate(6, control));
    for (var i = 0; i < clients.length; i++) {
      final c = paused[i];
      check(c['vote'] == null && c['pausedMs'] > 0 && c['pausedMs'] <= 90000 &&
          c['used'] == (i == 0), 'Inconsistent pause or quota');
    }
    await refuse(() => clients[actor].act(1, 'pass'), 'paused');
    stdout.writeln('Six live clients paused. Tie and duplicate rejected.');
    // The local clock only bounds the observation. Go is the authority.
    await Future<void>.delayed(const Duration(seconds: 89));
    final left = (await control(0))['pausedMs'] as int;
    if (left > 0) {
      await refuse(() => clients[actor].act(1, 'pass'), 'paused');
      await Future<void>.delayed(Duration(milliseconds: left + 50));
    }
    final resumed = await Future.wait(List.generate(6, control));
    check(elapsed.elapsedMilliseconds >= 90000 && resumed.every((c) =>
        c['pausedMs'] == 0 && c['vote'] == null), 'Incorrect resume');
    final after = (await clients[0].view())['state'];
    check(after['_rev'] == 1 && jsonEncode(first['game']) == jsonEncode(after['game']) &&
        jsonEncode(first['ledger']) == jsonEncode(after['ledger']), 'A blocked action was played');
    await refuse(() => propose(0), 'pause_used');
    final second = await propose(5);
    await Future<void>.delayed(const Duration(seconds: 30));
    await refuse(() => clients[1].vote(1, second, true), 'vote_expired');
    final expired = await control(5);
    check(expired['vote'] == null && expired['used'] == false, 'Expired pause consumed');
    await control(actor);
    await clients[actor].act(1, 'pass');
    check((await clients[0].view())['rev'] == 2, 'No move after resume');
    print('90 s auto-resume, prior quota, other seat, 30 s expiry and one accepted move OK');
  } finally {
    for (final c in clients) {
      c.close();
    }
  }
}
