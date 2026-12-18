import '../../../../app/app_scope.dart';
import '../../../../core/base/base_state.dart';
import '../../../../core/base/base_view_model.dart';
import '../../../../core/utils/debouncer.dart';
import '../../../../models/movie.dart';
import '../../data/repositories/movies_repository.dart';

class HomeRadarViewModel extends BaseViewModel {
  HomeRadarViewModel(
      {MoviesRepository? repository,
      Duration searchDelay = const Duration(milliseconds: 500)})
      : _repository = repository ?? AppScope.instance.moviesRepository,
        _debouncer = Debouncer(searchDelay);
  final MoviesRepository _repository;
  int _generation = 0;
  final Debouncer _debouncer;

  ViewStatus status = ViewStatus.initial;
  List<Movie> trendingMovies = <Movie>[];
  List<Movie> mindfuckMovies = <Movie>[];
  List<Movie> exMovies = <Movie>[];
  List<Movie> horrorMovies = <Movie>[];
  List<Movie> indieMovies = <Movie>[];
  List<Movie> searchResults = <Movie>[];
  bool isSearching = false;
  String query = '';

  @override
  Future<void> initialize() async {
    await loadTrending();
  }

  Future<void> loadTrending() async {
    status = ViewStatus.loading;
    notifyListeners();

    final repository = _repository;
    final results = await Future.wait<List<Movie>>(<Future<List<Movie>>>[
      repository.getTrending(),
      repository.getDiscoverMovies('878,9648'),
      repository.getDiscoverMovies('10749,18'),
      repository.getDiscoverMovies('27,53'),
      repository.getDiscoverMovies('10402,36'),
    ]);

    trendingMovies = results[0];
    mindfuckMovies = results[1];
    exMovies = results[2];
    horrorMovies = results[3];
    indieMovies = results[4];
    status = ViewStatus.content;
    notifyListeners();
  }

  void onSearchChanged(String value) {
    query = value;
    setError(null);
    final generation = ++_generation;
    _debouncer.cancel();
    final term = value.trim();
    searchResults = [];
    isSearching = term.length >= 2;
    notifyListeners();
    if (!isSearching) return;
    _debouncer.run(() async {
      try {
        final movies = await _repository.searchMovies(term);
        if (generation == _generation) {
          searchResults = movies;
        }
      } catch (_) {
        if (generation == _generation) {
          setError('Film araması başarısız oldu.');
        }
      } finally {
        if (generation == _generation) {
          isSearching = false;
          notifyListeners();
        }
      }
    });
  }

  @override
  Future<void> disposeViewModel() async {
    _generation++;
    _debouncer.dispose();
    await super.disposeViewModel();
  }
}
