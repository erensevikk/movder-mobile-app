package controllers

import (
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func chatPair(t *testing.T) (*chatConn, *websocket.Conn) {
	t.Helper()
	sockets := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var u websocket.Upgrader
		socket, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		sockets <- socket
	}))
	t.Cleanup(server.Close)
	peer, _, err := websocket.DefaultDialer.Dial("ws"+server.URL[4:], nil)
	if err != nil {
		t.Fatal(err)
	}
	conn := &chatConn{Conn: <-sockets}
	t.Cleanup(func() { conn.Close(); peer.Close() })
	return conn, peer
}

func TestConcurrentChatBroadcasts(t *testing.T) {
	conn, peer := chatPair(t)
	joinRoom(t.Name(), "u", conn)
	defer leaveRoom(t.Name(), "u", conn)
	var wg sync.WaitGroup
	for _, kind := range []string{"message", "read_receipt"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				broadcastToRoom(t.Name(), ChatMessage{Type: kind})
			}
		}()
	}
	peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	counts := map[string]int{}
	for range 200 {
		var msg ChatMessage
		if err := peer.ReadJSON(&msg); err != nil {
			t.Fatal(err)
		}
		counts[msg.Type]++
	}
	wg.Wait()
	if counts["message"] != 100 || counts["read_receipt"] != 100 {
		t.Fatal(counts)
	}
}

func TestDeliveryRequiresStorage(t *testing.T) {
	sender, peer := chatPair(t)
	receiver, other := chatPair(t)
	joinRoom(t.Name(), "a", sender)
	joinRoom(t.Name(), "b", receiver)
	defer leaveRoom(t.Name(), "a", sender)
	defer leaveRoom(t.Name(), "b", receiver)
	peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	other.SetReadDeadline(time.Now().Add(3 * time.Second))
	msg := ChatMessage{Type: "message", Status: "delivered", RoomID: t.Name(), Content: "failed"}
	deliverChatMessage(sender, msg, func(ChatMessage) error { return http.ErrServerClosed })
	var got ChatMessage
	if err := peer.ReadJSON(&got); err != nil || got.Type != "error" || got.Status != "" {
		t.Fatal(err, got)
	}
	msg.Content = "saved"
	saved := false
	deliverChatMessage(sender, msg, func(m ChatMessage) error { saved = m.Content == "saved"; return nil })
	if !saved {
		t.Fatal("kayıt atlandı")
	}
	for _, p := range []*websocket.Conn{peer, other} {
		if err := p.ReadJSON(&got); err != nil || got.Content != "saved" || got.Status != "delivered" {
			t.Fatal(err, got)
		}
	}
}

func TestChatLimits(t *testing.T) {
	want := strings.Repeat("ş", 999) + "🎥"
	if got := chatContent(want + "a"); got != want {
		t.Fatal("UTF-8 sınırı bozuldu")
	}
	for i := 0; i <= wsMaxConnsPerUserPerRoom; i++ {
		conn := new(chatConn)
		if joinRoom(t.Name(), "u", conn) != (i < wsMaxConnsPerUserPerRoom) {
			t.Fatal(i)
		}
		defer leaveRoom(t.Name(), "u", conn)
	}
	conn, peer := chatPair(t)
	stop, err := conn.startHeartbeat(3 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	go peer.WriteMessage(websocket.TextMessage, make([]byte, wsMaxMessageSize+1))
	if _, _, err := conn.ReadMessage(); err != websocket.ErrReadLimit {
		t.Fatal(err)
	}
}

func TestIdleChatPong(t *testing.T) {
	conn, peer := chatPair(t)
	const wait = 600 * time.Millisecond
	stop, err := conn.startHeartbeat(wait)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	go peer.ReadMessage()
	timer := time.AfterFunc(wait*2, func() { peer.WriteMessage(websocket.TextMessage, []byte("ok")) })
	defer timer.Stop()
	time.AfterFunc(4*wait, func() { peer.Close() })
	if _, data, err := conn.ReadMessage(); err != nil || string(data) != "ok" {
		t.Fatal(err)
	}
}

func TestWebSocketOriginPolicy(t *testing.T) {
	t.Setenv("ALLOWED_ORIGINS", "https://a.test, https://b.test")
	for origin, want := range map[string]bool{"": true, "https://b.test": true, "https://bad.test": false} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Origin", origin)
		if upgrader.CheckOrigin(req) != want || matchWSUpgrader.CheckOrigin(req) != want {
			t.Fatal(origin)
		}
	}
	t.Setenv("ALLOWED_ORIGINS", "*")
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Origin", "https://other.test")
	if !matchWSUpgrader.CheckOrigin(req) || !upgrader.CheckOrigin(req) {
		t.Fatal("Geliştirme ortamı")
	}
}
