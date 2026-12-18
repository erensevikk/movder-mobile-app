package workers

import (
	amqp "github.com/rabbitmq/amqp091-go"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"movder-backend/models"
	"reflect"
	"testing"
)

func TestBadCSVDeliveryRejected(t *testing.T) {
	for _, body := range []string{"invalid", "{}"} {
		if processCSVMessage(amqp.Delivery{Body: []byte(body)}) {
			t.Fatal(body)
		}
	}
}

func TestListItemRedelivery(t *testing.T) {
	item := models.ListItem{ListID: primitive.NewObjectID(), TmdbID: 12, Position: 1}
	key, update := listItemUpsert(item)
	item.Position = 9
	again, _ := listItemUpsert(item)
	if len(key) != 2 || key["listId"] != item.ListID || key["tmdbId"] != 12 || !reflect.DeepEqual(key, again) || len(update) != 1 || update["$setOnInsert"] == nil {
		t.Fatal(key, update)
	}
}
