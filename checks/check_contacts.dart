// Run with the isolated service's test CA. No credentials or messages are printed.
import '../../mobile/lib/online_api.dart';
import '../../mobile/lib/online_player.dart';
import '../../mobile/lib/social.dart';
import 'cli_client.dart';

class _Memory implements OnlineStore {
  String? value;
  @override
  Future<String?> read() async => value;
  @override
  Future<void> save(String? text) async { value = text; }
}

void check(bool valid, String reason) {
  if (!valid) throw StateError(reason);
}

Future<void> denied(String reason, Future<dynamic> Function() call) async {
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
  OnlinePlayer player([OnlineStore? profile]) {
    final api = testOnlineClient(store: _Memory(), engine:'0.1.1+2');
    clients.add(api);
    return OnlinePlayer(api, profile ?? _Memory());
  }
  try {
    final saved = _Memory();
    final a = player(saved), b = player(), c = player();
    final alice = (await a.refresh(nick:'Iris'))!.id;
    final bob = (await b.refresh(nick:'Leo'))!.id;
    await c.refresh(nick:'Elle');
    check(!(await a.friends()).visible, 'Default visibility');
    await a.friends(action:'request', peer:bob);
    check((await b.friends()).find(alice)?.relation == 'incoming', 'No request');
    await denied('no_request', () => a.friends(action:'accept', peer:bob));
    final left = (await b.friends(action:'accept', peer:alice)).find(alice)!;
    final right = (await a.friends()).find(bob)!;
    check(left.status == 'hidden' && right.status == 'hidden', 'Default presence');
    await a.friends(action:'show');
    await a.pulse(true);
    check((await b.friends()).find(alice)?.status == 'online', 'No heartbeat');
    check((await c.friends()).contacts.isEmpty, 'Bystander saw a contact');
    final draft = ChatDraft('A test round');
    await a.messages(right, draft:draft);
    await a.messages(right, draft:draft);
    final inbox = await b.messages(left);
    check(inbox.lines.length == 1 && inbox.unread == 1 &&
        !inbox.lines.single.mine && inbox.lines.single.text == draft.text,
        'Delivery or idempotency');
    await denied('chat_unavailable', () => c.messages(left));
    await denied('chat_unavailable', () => c.messages(left, draft:draft));
    await b.messages(left, seen:inbox.lines.single.id);
    check((await b.friends()).find(alice)?.unread == 0, 'Receipt');
    await a.pulse(false);
    check((await b.friends()).find(alice)?.status == 'recent', 'Rounded presence');
    await a.friends(action:'hide');
    check((await b.friends()).find(alice)?.status == 'hidden', 'Presence not hidden');
    await b.friends(action:'block', peer:alice);
    check((await a.friends()).find(bob) == null, 'Blocked contact still visible');
    await denied('chat_unavailable', () => a.messages(right));
    await denied('chat_unavailable', () => b.messages(left, draft:draft));
    await denied('contact_unavailable', () => a.friends(action:'request', peer:bob));
    await b.friends(action:'unblock', peer:alice);
    await b.friends(action:'request', peer:alice);
    final renewed = (await a.friends(action:'accept', peer:bob)).find(bob)!;
    check(renewed.channel != right.channel && (await a.messages(renewed)).lines.isEmpty,
        'Thread retained after block');
    await denied('chat_unavailable', () => a.messages(right));
    await a.friends(action:'remove', peer:bob);
    await denied('chat_unavailable', () => a.messages(renewed));
    print('PASS HTTPS three profiles, consent, privacy, retries, receipt, block and removal');

    await a.create(6, 2, []);
    await b.join(room:a.api.code);
    final lobby = await a.api.lobby();
    check(lobby['canFill'] == true && lobby['members'] == 2, 'Missing host action');
    await b.api.lobby();
    await denied('cannot_fill', () => b.api.fillBots(2));
    await a.api.fillBots(2);
    final full = await a.api.lobby();
    final names = (full['botNames'] as List).cast<String>();
    check(full['members'] == 6 && full['humans'] == 2 && names.toSet().length == 4 &&
        names.every((name) => name.startsWith('Бот · ')), 'Incorrect fill');
    check((await b.api.lobby())['names'].join('|') == full['names'].join('|'), 'Guest labels');
    await denied('full', () => c.join(room:a.api.code));
    final again = player(saved);
    await again.recover();
    check((await again.api.lobby())['names'].join('|') == full['names'].join('|'),
        'Changes on recovery');
    check((await again.api.view())['rated'] == false, 'Rated private room');
    print('PASS HTTPS six seats, fill permission, bot labels, recovery and room limit');
  } on OnlineError catch (e) {
    throw StateError(e.code);
  } finally {
    for (final client in clients) { client.close(); }
  }
}
