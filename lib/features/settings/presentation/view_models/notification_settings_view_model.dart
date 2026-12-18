import '../../../../app/app_scope.dart';
import '../../../../core/base/base_state.dart';
import '../../../../core/base/base_view_model.dart';
import '../../../../core/base/view_effect.dart';
import '../../data/models/notification_settings_model.dart';
import '../../data/repositories/settings_repository.dart';

class NotificationSettingsViewModel extends BaseViewModel {
  NotificationSettingsViewModel({SettingsRepository? repository})
      : _repository = repository ?? AppScope.instance.settingsRepository;
  final SettingsRepository _repository;
  ViewStatus status = ViewStatus.initial;
  NotificationSettingsModel settings = const NotificationSettingsModel(
    pushEnabled: true,
    matchAlerts: true,
    messageAlerts: true,
    friendAlerts: true,
    inAppSounds: true,
    vibration: true,
  );

  @override
  Future<void> initialize() async {
    setError(null);
    status = ViewStatus.loading;
    notifyListeners();

    final result = await _repository.getNotificationSettings();
    if (result.isFailure) {
      status = ViewStatus.error;
      setError(result.failure!.message);
      return;
    }

    settings = result.data!;
    status = ViewStatus.content;
    notifyListeners();
  }

  Future<void> update(NotificationSettingsModel next) async {
    if (isLoading || status != ViewStatus.content) return;
    final previous = settings;
    settings = next;
    notifyListeners();

    final result = await guard(
      () => _repository.updateNotificationSettings(next),
    );

    if (result.isFailure) {
      settings = previous;
      notifyListeners();
      emitEffect(ShowSnackbarEffect(message: result.failure!.message));
      return;
    }

    settings = result.data!;
    notifyListeners();
  }
}
