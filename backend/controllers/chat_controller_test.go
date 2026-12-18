package controllers

import (
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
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
