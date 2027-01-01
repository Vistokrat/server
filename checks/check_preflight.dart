// Called only by checks/preflight/main.go with a fresh loopback trust root.
import 'dart:convert';

import '../../mobile/lib/online_api.dart';
import 'cli_client.dart';

class _RestoredSeat implements OnlineStore {
  @override
  Future<String?> read() async => jsonEncode({
    'root': onlineRoot,
    'room': '123456',
    'seat': 0,
    'token': 'T' * 32,
  });

  @override
  Future<void> save(String? value) async {
    throw StateError('A failed preflight must not replace the saved seat');
  }
}

Future<void> _denied(String code, Future<void> Function() call) async {
  try {
    await call();
  } on OnlineError catch (error) {
    if (error.code == code) return;
    throw StateError('Unexpected preflight error, expected $code');
  }
  throw StateError('Missing refusal, expected $code');
}

Future<void> main() async {
  final api = testOnlineClient(store: _RestoredSeat(), engine: '0.1.1+2');
  final key = 'a' * 64;
  Future<void> profile() async {
    final result = await api.profile(key, nick: 'Tester');
    if (result['ok'] != true) throw StateError('No profile acknowledgement');
  }
  Future<void> chat() async {
    final result = await api.thread(key, 'B' * 12, 'C' * 26,
        request: 'd' * 32, text: 'Loopback test');
    if (result['ok'] != true) throw StateError('No chat acknowledgement');
  }

  try {
    await api.restore();
    if (!api.connected) throw StateError('No restored seat');
    await _denied('server_incompatible', profile);
    await _denied('feature_mismatch', chat);
    await _denied('invalid_response', api.lobby);
    await profile();
    await chat();
    await api.lobby();
    // A previous success is not a permanent authorization to send a bearer.
    await _denied('server_incompatible', api.lobby);
    if (!api.connected || api.compatibility != null) {
      throw StateError('Incompatible service retained trust or lost the seat');
    }
    await _denied('feature_mismatch', () => api.fillBots(1));
    await api.fillBots(1);
    await api.presence(key, true);
    await _denied('server_incompatible', () => api.contacts(key, 'list', null));
  } finally {
    api.close();
  }
}
