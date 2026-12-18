import 'dart:async';
import 'package:flutter_test/flutter_test.dart';
import 'package:movder/core/base/app_failure.dart';
import 'package:movder/core/base/result.dart';
import 'package:movder/core/base/view_effect.dart';
import 'package:movder/features/chat/data/models/chat_model.dart';
import 'package:movder/features/chat/data/services/chat_repository_impl.dart';
import 'package:movder/features/chat/presentation/view_models/chat_list_view_model.dart';

class _Chats extends Fake implements ChatRepository {
  final hidden = Completer<Result<void>>();
  int attempts = 0;
  List<String> ids = ['a', 'b', 'c'];
  bool fail = false;
  @override
  Future<Result<List<ChatRoomModel>>> getChatRooms() async {
    if (fail) return const Result.failure(AppFailure(message: 'Hata'));
    return Result.success([
      for (final id in ids)
        ChatRoomModel(roomId: id, targetUserId: id, username: 'Kişi $id')
    ]);
  }

  @override
  Future<Result<void>> hideChat(String roomId) {
    attempts++;
    return hidden.future;
  }
}

void main() {
  test('Abonelikler başarılı listeyle güncellenir', () async {
    final repo = _Chats()..ids = ['a', 'a', 'b', ''];
    final snapshots = <List<String>>[];
    final vm = ChatListViewModel(
        repository: repo,
        loggedIn: () => true,
        syncRooms: (rooms) async {
          snapshots.add([for (final r in rooms) r['roomId'] as String]);
        });
    addTearDown(vm.disposeViewModel);
    await vm.initialize();
    repo.fail = true;
    await vm.onRefresh();
    expect(snapshots, [
      ['a', 'b']
    ]);
    repo
      ..fail = false
      ..ids = ['b', 'c'];
    await vm.onRefresh();
    expect(snapshots.last, ['b', 'c']);
    repo.hidden.complete(const Result.success(null));
    await vm.hideChat('b');
    expect(snapshots.last, ['c']);
  });

  test('API false döndürdüğünde repository başarısız olur', () async {
    expect((await const ChatRepositoryImpl().hideChat('b')).isFailure, isTrue);
  });
  for (final ok in [false, true]) {
    test('Sohbet gizleme ve sırayı koruma $ok', () async {
      final repo = _Chats();
      final vm = ChatListViewModel(repository: repo, loggedIn: () => true);
      addTearDown(vm.disposeViewModel);
      await vm.initialize();
      final effect = ok ? null : vm.effects.first;
      final pending = vm.hideChat('b');
      await vm.hideChat('b');
      expect(repo.attempts, 1);
      expect(vm.rooms.map((r) => r.roomId), ['a', 'c']);
      repo.hidden.complete(ok
          ? const Result.success(null)
          : const Result.failure(AppFailure(message: 'Hata')));
      await pending;
      expect(vm.rooms.map((r) => r.roomId), ok ? ['a', 'c'] : ['a', 'b', 'c']);
      if (effect != null) {
        expect(await effect, isA<ShowSnackbarEffect>());
      }
    });
  }
}
