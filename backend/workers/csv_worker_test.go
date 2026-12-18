package workers

import (
	amqp "github.com/rabbitmq/amqp091-go"
	"testing"
)

func TestBadCSVDeliveryRejected(t *testing.T) {
	for _, body := range []string{"invalid", "{}"} {
		if processCSVMessage(amqp.Delivery{Body: []byte(body)}) {
			t.Fatal(body)
		}
	}
}
