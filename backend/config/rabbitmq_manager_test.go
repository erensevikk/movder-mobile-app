package config

import (
	"context"
	amqp "github.com/rabbitmq/amqp091-go"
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

func TestConfirmationSequence(t *testing.T) {
	ch := make(chan amqp.Confirmation, 3)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ch <- amqp.Confirmation{DeliveryTag: 1, Ack: true}
	ch <- amqp.Confirmation{DeliveryTag: 2, Ack: false}
	ch <- amqp.Confirmation{DeliveryTag: 3, Ack: true}
	if waitConfirm(ctx, ch, 2) == nil {
		t.Fatal("Eski ACK yeni NACK sonucunu ezdi")
	}
	if err := waitConfirm(ctx, ch, 3); err != nil {
		t.Fatal(err)
	}
	expired, stop := context.WithTimeout(ctx, 0)
	defer stop()
	if waitConfirm(expired, ch, 4) != context.DeadlineExceeded {
		t.Fatal("Zaman aşımı bekleniyordu")
	}
	close(ch)
	if waitConfirm(ctx, ch, 5) != amqp.ErrClosed {
		t.Fatal("Kapanış başarı sayıldı")
	}
}

func TestCSVConsumerRecovery(t *testing.T) {
	keys := deadLetterKeys()
	if len(keys) != 2 || keys[0] != "movder.dead" || keys[1] != "csv_import.dead" {
		t.Fatal(keys)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	attempts := 0
	retryConsumer(ctx, time.Millisecond, func() error {
		attempts++
		if attempts == 3 {
			cancel()
		}
		return amqp.ErrClosed
	})
	if attempts != 3 {
		t.Fatal(attempts)
	}
}
