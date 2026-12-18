import 'dart:async';
import 'package:flutter_test/flutter_test.dart';
import 'package:movder/core/base/result.dart';
import 'package:movder/features/notifications/data/models/notification_item_model.dart';
import 'package:movder/features/notifications/data/repositories/notifications_repository.dart';
import 'package:movder/features/notifications/presentation/view_models/notifications_view_model.dart';

class _Notifications extends Fake implements NotificationsRepository {
  int reads = 0;
  final pending = <Completer<Result<List<NotificationItemModel>>>>[];
  @override
  Future<Result<List<NotificationItemModel>>> getNotifications() {
    final c = Completer<Result<List<NotificationItemModel>>>();
    pending.add(c);
    return c.future;
  }

  @override
  Future<void> markAllAsRead() async {
    reads++;
  }
}

void main() {
  test('Yalnız görünür kalan sekme bildirimleri okur', () async {
    final repo = _Notifications();
    final vm = NotificationsViewModel(repository: repo, loggedIn: () => true);
    addTearDown(vm.disposeViewModel);
    await vm.initialize();
    expect(repo.pending, isEmpty);
    final first = vm.setVisible(true);
    await vm.setVisible(false);
    repo.pending.first.complete(const Result.success([]));
    await first;
    expect(repo.reads, 0);
    final second = vm.setVisible(true);
    repo.pending.last.complete(const Result.success([]));
    await second;
    await vm.setVisible(true);
    expect(repo.reads, 1);
  });
}
