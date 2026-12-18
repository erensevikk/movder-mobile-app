import 'package:flutter_test/flutter_test.dart';
import 'package:movder/core/base/result.dart';
import 'package:movder/features/lists/data/repositories/lists_repository.dart';
import 'package:movder/features/profile/data/models/movie_list_model.dart';
import 'package:movder/features/profile/presentation/view_models/user_detail_view_model.dart';

class _Lists extends Fake implements ListsRepository {
  int calls = 0;
  @override
  Future<Result<MovieListModel>> ensureFavoriteList() async {
    calls++;
    return Result.success(
        MovieListModel.fromMap({'id': 'server', 'isFavorite': true}));
  }
}

void main() {
  test('Başlık ve benzer isimli listeler favori kimliğini değiştirmez',
      () async {
    final repo = _Lists();
    final vm = UserDetailViewModel(
        userId: 'u',
        isMe: true,
        openImportOnStart: false,
        listsRepository: repo);
    addTearDown(vm.disposeViewModel);
    vm.lists = [
      MovieListModel.fromMap({'name': 'Favori Filmler', 'id': 'ordinary'}),
      MovieListModel.fromMap(
          {'name': 'Favorilerim', 'id': 'other', 'isFavorite': false})
    ];
    expect(vm.favoriteList, isNull);
    expect((await vm.resolveFavoriteList())!.id, 'server');
    for (final title in ['Favori Filmler', 'Sinema']) {
      vm.lists = [
        vm.lists.first,
        MovieListModel.fromMap(
            {'id': 'real', 'name': title, 'isFavorite': true})
      ];
      expect((await vm.resolveFavoriteList())!.id, 'real');
    }
    expect(repo.calls, 1);
  });
}
