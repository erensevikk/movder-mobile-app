package services

import "testing"

func TestStaleMatchUnregister(t *testing.T) {
	old := &MatchConn{UserID: "u"}
	current := &MatchConn{UserID: "u", TmdbID: 42, Send: make(chan []byte, 1), done: make(chan struct{})}
	h := &MatchHub{conns: map[string]*MatchConn{}}
	h.Register(current)
	h.Unregister(old.UserID, old)
	if !h.IsConnected("u") || current.TmdbID != 42 {
		t.Fatal("Yeni arama kayboldu")
	}
	select {
	case <-current.done:
		t.Fatal("Yeni bağlantı kapandı")
	default:
	}
	h.SendToUser("u", map[string]interface{}{"type": "match_found"})
	select {
	case <-current.Send:
	default:
		t.Fatal("Yeni bağlantı mesaj almadı")
	}
}
