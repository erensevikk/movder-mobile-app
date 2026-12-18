import 'package:flutter/material.dart';
import '../../../../app/app_scope.dart';
import '../../../../services/global_chat_service.dart';
import '../../../../core/base/base_view_model.dart';
import '../../../../core/base/view_effect.dart';
import '../../data/models/chat_model.dart';
import '../../data/services/chat_repository_impl.dart';
import '../views/chat_detail_screen.dart';

class ChatListViewModel extends BaseViewModel {
  ChatListViewModel(
      {ChatRepository? repository,
      bool Function()? loggedIn,
      Future<void> Function(List<Map<String, dynamic>>)? syncRooms})
      : _syncRooms = syncRooms ?? GlobalChatService.instance.init,
        _loggedIn =
            loggedIn ?? (() => AppScope.instance.authStorage.isLoggedIn),
        _repository = repository ?? const ChatRepositoryImpl();

  final ChatRepository _repository;
  final bool Function() _loggedIn;
  final _hiding = <String>{};

  final Future<void> Function(List<Map<String, dynamic>>) _syncRooms;
  int _loadId = 0;
  bool _closed = false;
  Future<void> _syncSubscriptions() {
    final byId = {
      for (final room in _rooms)
        if (room.roomId.isNotEmpty) room.roomId: room
    };
    return _syncRooms([
      for (final room in byId.values)
        {
          'roomId': room.roomId,
          'username': room.username,
          'avatarUrl': room.avatarUrl
        }
    ]);
  }

  // State
  List<ChatRoomModel> _rooms = [];
  String? _error;

  // Search State
  bool _isSearching = false;
  String _searchQuery = '';
  final TextEditingController searchController = TextEditingController();

  // Getters
  bool get isLoggedIn => _loggedIn();
  List<ChatRoomModel> get rooms => _hiding.isEmpty
      ? _rooms
      : _rooms.where((room) => !_hiding.contains(room.roomId)).toList();
  String? get error => _error;
  bool get hasError => _error != null;
  bool get isEmpty => rooms.isEmpty && !isLoading;

  bool get isSearching => _isSearching;
  String get searchQuery => _searchQuery;

  int get totalUnreadCount {
    int total = 0;
    for (var room in rooms) {
      total += room.unreadCount;
    }
    return total;
  }

  List<ChatRoomModel> get displayedRooms {
    if (!_isSearching || _searchQuery.trim().isEmpty) {
      return rooms;
    }
    final queryLower = _searchQuery.trim().toLowerCase();
    return rooms.where((room) {
      return room.username.toLowerCase().contains(queryLower);
    }).toList();
  }

  @override
  Future<void> initialize() async {
    searchController.addListener(_onSearchChanged);
    if (isLoggedIn) {
      await loadChatRooms();
    }
  }

  void _onSearchChanged() {
    _searchQuery = searchController.text;
    notifyListeners();
  }

  void toggleSearch() {
    _isSearching = !_isSearching;
    if (!_isSearching) {
      _searchQuery = '';
      searchController.clear();
    }
    notifyListeners();
  }

  Future<void> loadChatRooms() async {
    if (!isLoggedIn) return;

    setLoading(true);
    setError(null);

    final id = ++_loadId;
    final result = await _repository.getChatRooms();
    if (id != _loadId || _closed) return;

    if (result.isSuccess) {
      _error = null;
      _rooms = List.of(result.data ?? []);
      await _syncSubscriptions();
      if (id != _loadId || _closed) return;
    } else {
      _error =
          result.failure?.message ?? 'Sohbet odaları yüklenirken hata oluştu';
    }
    setLoading(false);
  }

  Future<void> hideChat(String roomId) async {
    if (!_rooms.any((room) => room.roomId == roomId) || !_hiding.add(roomId)) {
      return;
    }
    notifyListeners();
    final result = await _repository.hideChat(roomId);
    if (_closed) return;
    _hiding.remove(roomId);
    if (result.isSuccess) {
      _loadId++;
      setLoading(false);
      _rooms.removeWhere((room) => room.roomId == roomId);
      await _syncSubscriptions();
    }
    notifyListeners();
    if (result.isFailure) {
      emitEffect(ShowSnackbarEffect(
        message: result.failure?.message ?? 'Sohbet sunucuda silinemedi',
      ));
    }
  }

  void onChatTap(ChatRoomModel room) {
    _markRoomAsReadLocally(room.roomId);
    emitEffect(NavigateToEffect(
      pageBuilder: (context) => _buildChatDetailPage(room),
      onPopped: (_) {
        loadChatRooms();
      },
    ));
  }

  void _markRoomAsReadLocally(String roomId) {
    final index = _rooms.indexWhere((room) => room.roomId == roomId);
    if (index < 0) return;

    final room = _rooms[index];
    if (room.unreadCount == 0) return;

    _rooms[index] = ChatRoomModel(
      roomId: room.roomId,
      targetUserId: room.targetUserId,
      username: room.username,
      avatarSeed: room.avatarSeed,
      avatarUrl: room.avatarUrl,
      movieTitle: room.movieTitle,
      moviePoster: room.moviePoster,
      lastMessage: room.lastMessage,
      lastMessageTime: room.lastMessageTime,
      unreadCount: 0,
      isOnline: room.isOnline,
    );
    notifyListeners();
  }

  Widget _buildChatDetailPage(ChatRoomModel room) {
    return ChatDetailScreen(
      roomId: room.roomId,
      targetUserId: room.targetUserId,
      username: room.username,
      movieTitle: room.movieTitle,
      avatarSeed: room.avatarSeed,
      avatarUrl: room.avatarUrl,
      isOnline: room.isOnline,
      moviePoster: room.moviePoster,
    );
  }

  Future<void> onRefresh() => loadChatRooms();

  @override
  Future<void> disposeViewModel() async {
    _closed = true;
    searchController.removeListener(_onSearchChanged);
    searchController.dispose();
    await super.disposeViewModel();
  }
}
