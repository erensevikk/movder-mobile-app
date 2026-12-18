package config

import (
	"testing"
	"time"
)

// Geçersiz URI hemen hata verir. İlk tekrar bile test süresini aşar.
func TestRabbitUnavailable(t *testing.T) {
	m := NewRabbitMQManager(RabbitMQConfig{URI: "invalid://broker", MaxRetries: 10, RetryDelay: time.Minute})
	defer m.cancel()
	done := make(chan error, 1)
	go func() {
		_, err := m.GetPublishChannel()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Geçersiz bağlantı başarılı sayıldı")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Yayın kanalı kilitlendi")
	}
	if _, err := m.GetConsumeChannel("csv"); err == nil {
		t.Fatal("Bağlantısız tüketici başlatıldı")
	}
}
