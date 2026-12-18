package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

func TestMatchRouteAuth(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-only-key")
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"userId": "user"}).SignedString([]byte("test-only-key"))
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	MatchRoutes(r)
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/ws", http.StatusUnauthorized},
		{"/ws?token=invalid", http.StatusUnauthorized},
		// Geçerli token yükseltme adımına ulaşır. Normal HTTP isteği burada 400 alır.
		{"/ws?token=" + token, http.StatusBadRequest},
		{"/check?token=" + token, http.StatusUnauthorized},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/match"+tc.path, nil))
		if w.Code != tc.want {
			t.Errorf("Yanıt %d, beklenen %d", w.Code, tc.want)
		}
	}
}
