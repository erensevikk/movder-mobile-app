package controllers

import (
	"strings"
	"testing"

	"github.com/gin-gonic/gin/binding"
)

func TestRegisterRequest(t *testing.T) {
	body := `{"username":"deniz","email":"test@example.org","password":"123456","city":"Bursa","birthDate":"1995-01-01","birthYear":1995,
	"friends":["000000000000000000000001"],"privacySettings":{"profileVisibility":"public"},"letterboxdImported":true,"avatarUrl":"test"}`
	var req registerRequest
	if err := binding.JSON.BindBody([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	u := req.user()
	if u.Username != "deniz" || u.BirthDate != "1995-01-01" || len(u.Friends) != 0 || u.PrivacySettings != nil || u.LetterboxdImported || u.AvatarURL != "" {
		t.Fatal("Kayıt alanları yanlış aktarıldı")
	}
	for _, value := range []string{"deniz", "test@example.org", "123456", "Bursa", "1995-01-01"} {
		var invalid registerRequest
		if binding.JSON.BindBody([]byte(strings.Replace(body, value, "", 1)), &invalid) == nil {
			t.Error("Eksik zorunlu alan kabul edildi")
		}
	}
}

func TestRegistrationEnablesAlerts(t *testing.T) {
	s := registerRequest{}.user().NotificationSettings
	if !s.PushEnabled || !s.MatchAlerts || !s.MessageAlerts || !s.FriendAlerts {
		t.Fatal(s)
	}
}
