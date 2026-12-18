import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:shared_preferences/shared_preferences.dart';
import 'package:movder/core/network/api_client.dart';
import 'package:movder/core/services/auth_storage_service.dart';
import 'package:movder/features/settings/data/services/settings_repository_impl.dart';
import 'package:movder/features/settings/presentation/view_models/notification_settings_view_model.dart';

class _Http extends Fake implements http.Client {
  int code = 500;
  int writes = 0;
  @override
  Future<http.Response> get(Uri url, {Map<String, String>? headers}) async =>
      http.Response('{"notificationSettings":{"matchAlerts":false}}', code);
  @override
  Future<http.Response> put(Uri url,
      {Map<String, String>? headers, Object? body, dynamic encoding}) async {
    writes++;
    return http.Response('{}', code);
  }
}

void main() {
  test('GET ve PUT hataları tercihleri değiştirmez', () async {
    SharedPreferences.setMockInitialValues({});
    final client = _Http();
    final storage = AuthStorageService.instance;
    final repo = SettingsRepositoryImpl(
        apiClient: ApiClient(authStorage: storage, httpClient: client),
        authStorage: storage);
    expect((await repo.getNotificationSettings()).isFailure, isTrue);
    final vm = NotificationSettingsViewModel(repository: repo);
    addTearDown(vm.disposeViewModel);
    client.code = 200;
    await vm.initialize();
    expect(vm.settings.matchAlerts, isFalse);
    final previous = vm.settings;
    client.code = 503;
    final next = previous.copyWith(matchAlerts: true, vibration: false);
    final pending = vm.update(next);
    await vm.update(previous);
    await pending;
    expect(client.writes, 1);
    expect(vm.settings, same(previous));
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getBool('vibration'), isNull);
    client.code = 200;
    await vm.update(next);
    expect(vm.settings, same(next));
    expect(prefs.getBool('vibration'), isFalse);
  });
}
