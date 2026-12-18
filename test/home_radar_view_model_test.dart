import 'dart:async';
import 'package:flutter_test/flutter_test.dart';
import 'package:movder/features/home/data/repositories/movies_repository.dart';
import 'package:movder/features/home/presentation/view_models/home_radar_view_model.dart';
import 'package:movder/models/movie.dart';

class _Movies extends Fake implements MoviesRepository {
  final calls = <String, Completer<List<Movie>>>{};
  @override
  Future<List<Movie>> searchMovies(String query) =>
      (calls[query] = Completer<List<Movie>>()).future;
}

void main() {
  test('Geç yanıtlar ve kısa sorgu yeni sonuçları değiştirmez', () async {
    final repo = _Movies();
    final vm = HomeRadarViewModel(repository: repo, searchDelay: Duration.zero);
    addTearDown(vm.disposeViewModel);
    Future<void> tick() => Future<void>.delayed(Duration.zero);
    vm.onSearchChanged('eski');
    await tick();
    vm.onSearchChanged('yeni');
    await tick();
    final movie = Movie(
        id: 1,
        title: 'Yeni',
        overview: '',
        releaseDate: '',
        voteAverage: 0,
        voteCount: 0);
    repo.calls['yeni']!.complete([movie]);
    await tick();
    repo.calls['eski']!.complete([]);
    await tick();
    expect(vm.searchResults, [movie]);
    vm.onSearchChanged('bekle');
    await tick();
    vm.onSearchChanged('iptal');
    vm.onSearchChanged('a');
    repo.calls['bekle']!.complete([movie]);
    await tick();
    expect(repo.calls.containsKey('iptal'), isFalse);
    expect(vm.searchResults, isEmpty);
    expect(vm.isSearching, isFalse);
  });
}
