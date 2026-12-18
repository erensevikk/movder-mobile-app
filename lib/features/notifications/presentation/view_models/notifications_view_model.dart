import 'package:flutter/material.dart';

import '../../../../app/app_scope.dart';
import '../../../../core/base/base_state.dart';
import '../../../../core/base/base_view_model.dart';
import '../../../../core/base/view_effect.dart';
import '../../data/models/notification_item_model.dart';
import '../../data/repositories/notifications_repository.dart';

class NotificationsViewModel extends BaseViewModel {
  NotificationsViewModel(
      {NotificationsRepository? repository,
      bool visible = false,
      bool Function()? loggedIn})
      : _repository = repository ?? AppScope.instance.notificationsRepository,
        _visible = visible,
        _loggedIn =
            loggedIn ?? (() => AppScope.instance.authStorage.isLoggedIn);
  final NotificationsRepository _repository;
  final bool Function() _loggedIn;
  bool _visible;
  int _generation = 0;

  Future<void> setVisible(bool value) async {
    if (_visible == value) return;
    _visible = value;
    _generation++;
    if (value) await load();
  }

  @override
  Future<void> disposeViewModel() async {
    _visible = false;
    _generation++;
    await super.disposeViewModel();
  }

  ViewStatus status = ViewStatus.initial;
  List<NotificationItemModel> notifications = <NotificationItemModel>[];

  bool get isLoggedIn => _loggedIn();

  @override
  Future<void> initialize() async {
    if (isLoggedIn) {
      await load();
    }
  }

  Future<void> load() async {
    if (!_visible || !isLoggedIn) return;
    final generation = ++_generation;
    setError(null);

    status = ViewStatus.loading;
    notifyListeners();

    final result = await _repository.getNotifications();
    if (generation != _generation || !isLoggedIn) return;
    if (result.isFailure) {
      status = ViewStatus.error;
      setError(result.failure!.message);
      return;
    }

    notifications = result.data!;
    status = notifications.isEmpty ? ViewStatus.empty : ViewStatus.content;
    notifyListeners();
    if (_visible && generation == _generation) {
      await _repository.markAllAsRead();
    }
  }

  Future<void> deleteNotification(String notificationId) async {
    final previous = List<NotificationItemModel>.from(notifications);
    notifications =
        notifications.where((item) => item.id != notificationId).toList();
    status = notifications.isEmpty ? ViewStatus.empty : ViewStatus.content;
    notifyListeners();

    final result = await _repository.deleteNotification(notificationId);
    if (result.isSuccess) {
      return;
    }

    notifications = previous;
    status = notifications.isEmpty ? ViewStatus.empty : ViewStatus.content;
    notifyListeners();
    emitEffect(
      const ShowSnackbarEffect(
        message: 'Bildirim silinemedi.',
        backgroundColor: Colors.orangeAccent,
      ),
    );
  }
}
