import 'package:flutter_test/flutter_test.dart';
import 'package:movder/core/base/app_failure.dart';
import 'package:movder/core/base/result.dart';
import 'package:movder/core/base/view_effect.dart';
import 'package:movder/features/auth/data/repositories/auth_repository.dart';
import 'package:movder/features/auth/presentation/view_models/login_view_model.dart';
import 'package:movder/features/auth/presentation/view_models/register_view_model.dart';
import 'package:movder/shared/models/app_user.dart';

class _Auth extends Fake implements AuthRepository {
  _Auth(this.ok);
  final bool ok;
  final calls = <String>[];
  Result<AppUser> answer(String name) {
    calls.add(name);
    return ok
        ? const Result.success(AppUser(id: '1', username: 'Ada'))
        : const Result.failure(AppFailure(message: 'Hata'));
  }

  @override
  Future<Result<AppUser>> login(
          {required String identifier, required String password}) async =>
      answer(identifier);
  @override
  Future<Result<AppUser>> register(
          {required String username,
          required String email,
          required String password,
          required String city,
          required DateTime birthDate,
          required bool kvkkApproved,
          required bool termsApproved}) async =>
      answer(username);
}

void main() {
  for (final ok in [true, false]) {
    test('Giriş ve kayıt sonucu $ok', () async {
      final repo = _Auth(ok);
      final login = LoginViewModel(repository: repo);
      final register = RegisterViewModel(repository: repo);
      for (final vm in [login, register]) {
        addTearDown(vm.disposeViewModel);
        if (ok) {
          expectLater(
              vm.effects,
              emitsInOrder(
                  [isA<ShowSnackbarEffect>(), isA<NavigateToEffect>()]));
        }
      }
      await login.submit(identifier: ' Ada ', password: 'Test123');
      await register.submit(
          username: ' Deniz ',
          email: 'a@example.org',
          password: 'Test123',
          confirmPassword: 'Test123',
          city: 'Bursa',
          birthDate: DateTime(2000),
          kvkkApproved: true,
          termsApproved: true);
      expect(repo.calls, ['Ada', 'Deniz']);
      for (final vm in [login, register]) {
        expect(vm.errorMessage, ok ? null : 'Hata');
      }
    });
  }
}
