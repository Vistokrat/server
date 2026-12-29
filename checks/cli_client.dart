// The CLI runs the app transport without an installed APK. Read the actual
// client checkout so CI cannot claim compatibility for an older app version.
import 'dart:io';

import '../../mobile/lib/online_api.dart';

final _appVersion = RegExp(r'^version:\s*(\d+\.\d+\.\d+)\+[1-9]\d*\s*$', multiLine: true)
    .allMatches(File.fromUri(Platform.script.resolve('../../mobile/pubspec.yaml')).readAsStringSync())
    .single[1]!;

OnlineApi testOnlineClient({
  OnlineStore? store,
  String engine = '0.1.1',
  int rules = 1,
}) => OnlineApi(
  store: store,
  readBuild: () async => ClientBuild(app: _appVersion, engine: engine, rules: rules),
);
