// Counts an app's use on the duckfunnel server at the address given, as the public client whose ID
// and secret follow: what the server's own tests run to see a Dart app's events arrive. The first
// run has no connection, so what it counts waits in a file; the second, whose clock is three days
// behind, sends it. Then a second install counts something and is forgotten. It prints what was
// lost, a line each.
import 'dart:async';
import 'dart:io';

import 'package:duckfunnel/duckfunnel.dart';

Future<void> main(List<String> args) async {
  final [server, id, secret, kept] = args;
  final file = File(kept);

  Duckfunnel app(String server, {String install = 'phone-1', DateTime Function() clock = DateTime.now}) => Duckfunnel(
    Uri.parse(server),
    id: id,
    secret: secret,
    install: () => install,
    host: () => (
      appVersion: '1.2.3',
      os: System.ios,
      osVersion: '26.4',
      device: Device.phone,
      browser: null,
      userAgent: null,
    ),
    store: (
      load: () async => await file.exists() ? file.readAsString() : null,
      save: (waiting) async => file.writeAsString(waiting),
    ),
    report: (lost) => stdout.writeln(lost),
    clock: clock,
  );

  DateTime behind() => DateTime.now().subtract(const Duration(days: 3));

  // Nothing listens on port 1.
  final offline = app('http://127.0.0.1:1', clock: behind);
  offline.daily('app_opened');
  offline.daily('app_opened');
  offline.track('Not snake case');
  offline.track('played', properties: {'kind': 'song'});
  await offline.close();

  final online = app(server, clock: behind);
  // Before what waits has been read, which stays all the same.
  online.daily('app_opened');
  await online.start();
  await online.here();
  await online.close();

  final gone = app(server, install: 'phone-2');
  gone.track('app_opened');
  // Forgotten while its event is on the way.
  unawaited(gone.flush());
  if (!await gone.forget('phone-2')) stdout.writeln('phone-2 is still here');
  await gone.close();
}
