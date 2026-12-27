/// Sends an app's events to a duckfunnel server (`POST /v1/in` of its `openapi.yaml`) as a public
/// client.
///
/// ```dart
/// final duckfunnel = Duckfunnel(
///   Uri.parse('https://huh.example.com'),
///   id: id, // A public client's, as `duckfunnel client --kind public` printed them.
///   secret: secret,
///   install: () => settings.install,
///   allowed: () => settings.countUse,
///   store: (load: file.readAsString, save: file.writeAsString),
/// );
/// await duckfunnel.start();
/// duckfunnel.daily('app_opened');
/// duckfunnel.track('note_written', properties: {'kind': 'list'});
/// ```
///
/// It never fails its program: it drops what it can't send, and tells [Duckfunnel.report]. What a
/// lost connection, a 429 or a 5xx kept from going waits, across runs too when there is a
/// [Duckfunnel.store], and goes again under the same ID, which duckfunnel stores once.
///
/// An app may be offline for days with a clock that is off, so an event keeps the time it happened,
/// moved by how far this device's clock is from the server's.
library;

import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:http/http.dart' as http;
import 'package:http_parser/http_parser.dart';

import 'src/gen/models.dart';

export 'src/gen/models.dart' show Device, System;

/// What duckfunnel takes from a public client at once.
const _mostAtOnce = 100;
const _callTimeout = Duration(seconds: 30);

/// A clock this far from the server's is wrong, not just slow to hear from.
const _offClock = Duration(minutes: 2);

/// Where events that couldn't go yet are kept between runs: one string, written whole.
typedef Store = ({Future<String?> Function() load, Future<void> Function(String waiting) save});

/// What the app runs on. Leave out what isn't known: duckfunnel reads the rest from [userAgent].
typedef Host = ({
  String? appVersion,
  System? os,
  String? osVersion,
  Device? device,
  String? browser,
  String? userAgent,
});

/// What duckfunnel refused, and will refuse again.
final class DuckfunnelRefusal implements Exception {
  const DuckfunnelRefusal(this.status, this.reason, {this.event});

  final int status;
  final String reason;

  /// The name of the one event refused, if it was one.
  final String? event;

  @override
  String toString() => 'duckfunnel refused ${event ?? 'the client'} with $status: $reason';
}

/// A server that can't be reached, or can't answer now.
final class _Later implements Exception {
  const _Later(this.why);
  final Object why;
}

/// Sends events to a duckfunnel server.
final class Duckfunnel {
  Duckfunnel(
    this.server, {
    required String id,
    required String secret,
    required this.install,
    this.allowed = _always,
    this.host = _nowhere,
    this.store,
    this.report,
    http.Client? client,
    DateTime Function() clock = DateTime.now,
    this.gather = const Duration(seconds: 2),
    this.again = const Duration(minutes: 1),
    this.mostWaiting = 300,
  }) : _authorization = 'Basic ${base64.encode(utf8.encode('$id:$secret'))}',
       _client = client ?? http.Client(),
       _ownsClient = client == null,
       _clock = clock;

  /// The ingest origin, such as `https://huh.example.com`. Give it a host of its own whose name no
  /// blocklist has: ad blockers drop requests to hosts such as `analytics.*`.
  final Uri server;

  /// This install's ID. Nothing is counted while there is none.
  final String? Function() install;

  /// Whether events may go, now: asked for every event and again before sending.
  final bool Function() allowed;

  final Host Function() host;
  final Store? store;

  /// Told what is lost: a [DuckfunnelRefusal], how many events duckfunnel took and left out, or
  /// what [store] threw. duckfunnel keeps no log of it, so this is where to see it.
  final void Function(Object lost)? report;

  /// Events wait this long for others to go with them.
  final Duration gather;

  /// What couldn't go is sent again after this.
  final Duration again;

  /// How many events wait at most; past it the oldest are dropped.
  final int mostWaiting;

  final String _authorization;
  final http.Client _client;
  final bool _ownsClient;
  final DateTime Function() _clock;

  /// Events to send, oldest first.
  final _waiting = <NewEvent>[];

  /// The `daily` events this run has counted.
  final _counted = <String>{};
  Timer? _timer;
  Future<void>? _sending;
  Future<void> _saving = Future.value();
  bool _closed = false;

  /// The server's clock less this device's, as its last answer said; zero while that's within
  /// [_offClock], or in a browser, which isn't shown it.
  Duration _skew = Duration.zero;

  /// Reads what a previous run left waiting, and sends it.
  Future<void> start() async {
    await _loaded;
    _schedule(gather);
  }

  /// What a previous run left waiting is read once, and before anything is written over it: an event
  /// may be counted before [start].
  late final Future<void> _loaded = _load();

  Future<void> _load() async {
    try {
      final kept = await store?.load();
      if (kept == null || kept.isEmpty) return;
      _waiting.insertAll(0, [for (final event in jsonDecode(kept) as List<Object?>) NewEvent.fromJson(event)]);
    } catch (e) {
      _tell(e);
    }
  }

  /// Counts an event the client may send: register its name, or duckfunnel refuses it. [id] makes
  /// counting it again safe: the same one is stored once.
  void track(String name, {Map<String, Object>? properties, String? id}) {
    final install = this.install();
    if (_closed || install == null || !allowed()) return;
    final host = this.host();
    _waiting.add(
      NewEvent(
        id: id ?? newId(),
        name: name,
        time: _clock().toUtc().toIso8601String(),
        install: install,
        os: host.os,
        osVersion: host.osVersion,
        browser: host.browser,
        device: host.device,
        userAgent: host.userAgent,
        appVersion: host.appVersion,
        properties: properties == null || properties.isEmpty ? null : properties,
      ),
    );
    if (_waiting.length > mostWaiting) _waiting.removeRange(0, _waiting.length - mostWaiting);
    _save();
    _schedule(gather);
  }

  /// Counts [name] once a UTC day for this install, and for each [of], such as one note's ID, which
  /// only makes the event's own ID and so should say nothing by itself. Call it whenever it is
  /// true: as the app comes to the front, and once a minute while it stays there. What makes
  /// someone active, as `activeEvents` of the project's config.
  void daily(String name, {String? of, Map<String, Object>? properties}) {
    final install = this.install();
    if (install == null || !allowed()) return;
    final day = _clock().add(_skew).toUtc().toIso8601String().substring(0, 10);
    final id = [name, install, day, ?of].join(':');
    if (_counted.add(id)) track(name, id: id, properties: properties);
  }

  /// Says the app is in front of someone now. Send it once a minute while it is. A lost one doesn't
  /// matter, so it asks once.
  Future<void> here() async {
    final install = this.install();
    if (_closed || install == null || !allowed()) return;
    final host = this.host();
    try {
      await _post(
        'here',
        Online(
          install: install,
          os: host.os,
          osVersion: host.osVersion,
          browser: host.browser,
          device: host.device,
          userAgent: host.userAgent,
        ),
      );
    } on _Later {
      // The next minute's.
    } catch (e) {
      _tell(e);
    }
  }

  /// Deletes everything [install] sent, and what still waits. False when it couldn't be done now:
  /// ask again later. It works when [allowed] says no, since that is often why.
  Future<bool> forget(String install) async {
    await _loaded;
    _waiting.removeWhere((event) => event.install == install);
    _counted.clear();
    _save();
    // What is on its way would arrive after the deletion, and stay.
    await _sending;
    try {
      await _post('forget', Forget(install: install));
      return true;
    } on _Later {
      return false;
    } catch (e) {
      _tell(e);
      return false;
    }
  }

  /// Sends what waits, now. What can't go keeps waiting.
  Future<void> flush() => _sending ??= _sendAll().whenComplete(() => _sending = null);

  /// Sends what waits and stops.
  Future<void> close() async {
    await flush();
    _closed = true;
    _timer?.cancel();
    await _saving;
    if (_ownsClient) _client.close();
  }

  void _schedule(Duration after) {
    if (_closed || _waiting.isEmpty) return;
    _timer ??= Timer(after, () {
      _timer = null;
      unawaited(flush());
    });
  }

  Future<void> _sendAll() async {
    _timer?.cancel();
    _timer = null;
    if (!allowed()) {
      if (_waiting.isEmpty) return;
      _waiting.clear();
      return _save();
    }
    while (_waiting.isNotEmpty) {
      final batch = _waiting.take(_mostAtOnce).toList();
      try {
        await _send(batch);
      } on _Later {
        return _schedule(again);
      } catch (e) {
        // This client, not its events: they wait for it to be let in.
        _tell(e);
        return _schedule(again);
      }
      _waiting.removeWhere(batch.contains);
      _save();
    }
  }

  /// Settles [events], or throws for them all to wait. Refused ones go again in halves, until each
  /// bad one is alone and only it is dropped. Ones left out when this very answer showed that this
  /// device's clock is off go once more, by the server's.
  Future<void> _send(List<NewEvent> events, {bool moved = false}) async {
    final skew = _skew;
    final Stored stored;
    try {
      stored = Stored.fromJson(
        await _post('in', NewEvents(events: [for (final event in events) _onServerClock(event, skew)])),
      );
    } on DuckfunnelRefusal catch (e) {
      if (e.status != 400 && e.status != 413) rethrow;
      if (events.length == 1) return _tell(DuckfunnelRefusal(e.status, e.reason, event: events.single.name));
      final half = events.length ~/ 2;
      await _send(events.sublist(0, half));
      return _send(events.sublist(half));
    }
    if (stored.dropped == 0) return;
    if (!moved && (_skew - skew).abs() >= _offClock) return _send(events, moved: true);
    _tell('duckfunnel left out ${stored.dropped} of ${events.length} events');
  }

  /// [event] as the server's clock stamps it, and never past its now.
  NewEvent _onServerClock(NewEvent event, Duration skew) {
    final at = DateTime.tryParse(event.time ?? '');
    if (at == null) return event;
    final now = _clock().add(skew), moved = at.add(skew);
    final time = (moved.isAfter(now) ? now : moved).toUtc();
    return time.isAtSameMomentAs(at)
        ? event
        : NewEvent.fromJson({...event.toJson(), 'time': time.toIso8601String()});
  }

  /// Asks once. A [DuckfunnelRefusal] is final; a [_Later] may pass.
  Future<Object?> _post(String path, Object body) async {
    final http.Response response;
    final asked = _clock();
    try {
      response = await _client
          .post(
            server.resolve('/v1/$path'),
            headers: {'authorization': _authorization, 'content-type': 'application/json'},
            body: jsonEncode(body),
          )
          .timeout(_callTimeout);
    } catch (e) {
      throw _Later(e);
    }
    _heardClock(response.headers['date'], asked, _clock());
    if (response.statusCode == 200) return jsonDecode(response.body);
    if (response.statusCode == 204) return null;
    final reason = _reason(response);
    if (response.statusCode == 429 || response.statusCode >= 500) throw _Later(reason);
    throw DuckfunnelRefusal(response.statusCode, reason);
  }

  void _heardClock(String? date, DateTime asked, DateTime heard) {
    if (date == null) return;
    try {
      final skew = parseHttpDate(date).difference(asked.add(heard.difference(asked) ~/ 2));
      _skew = skew.abs() < _offClock ? Duration.zero : skew;
    } on FormatException {
      // A proxy's own idea of a date.
    }
  }

  void _save() {
    final store = this.store;
    if (store == null) return;
    _saving = _saving.then((_) async {
      await _loaded;
      try {
        await store.save(_waiting.isEmpty ? '' : jsonEncode(_waiting));
      } catch (e) {
        _tell(e);
      }
    });
  }

  void _tell(Object lost) {
    try {
      report?.call(lost);
    } catch (_) {
      // Counting must never be what fails its program.
    }
  }
}

bool _always() => true;

Host _nowhere() => (appVersion: null, os: null, osVersion: null, device: null, browser: null, userAgent: null);

String _reason(http.Response response) {
  try {
    return Refusal.fromJson(jsonDecode(response.body)).error;
  } catch (_) {
    // Not duckfunnel's own words, such as a proxy's page.
    return response.reasonPhrase ?? '';
  }
}

/// A random ID (UUID version 4), for an event or an install.
String newId() {
  final random = Random.secure();
  final bytes = [for (var i = 0; i < 16; i++) random.nextInt(256)];
  bytes[6] = bytes[6] & 0x0f | 0x40;
  bytes[8] = bytes[8] & 0x3f | 0x80;
  final hex = [for (final byte in bytes) byte.toRadixString(16).padLeft(2, '0')].join();
  return [
    hex.substring(0, 8),
    hex.substring(8, 12),
    hex.substring(12, 16),
    hex.substring(16, 20),
    hex.substring(20),
  ].join('-');
}
