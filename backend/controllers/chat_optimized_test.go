package controllers

import (
	"go.mongodb.org/mongo-driver/bson"
	"testing"
)

func TestHiddenChatRooms(t *testing.T) {
	if roomVisible("42", 0) || roomVisible("42", 41) || roomVisible("42", 42) || !roomVisible("42", 43) || !roomVisible("", 0) {
		t.Fatal("Gizleme sınırı")
	}
	pipeline := chatRoomPipeline("u", map[string]string{"r": "42"})
	cutoff := pipeline[1]["$addFields"].(bson.M)["hiddenAt"].(bson.M)["$switch"].(bson.M)
	if cutoff["branches"].(bson.A)[0].(bson.M)["then"] != int64(42) {
		t.Fatal(cutoff)
	}
	for _, stage := range pipeline[2:4] {
		lookup := stage["$lookup"].(bson.M)
		match := lookup["pipeline"].([]bson.M)[0]["$match"].(bson.M)
		if lookup["let"].(bson.M)["hiddenAt"] != "$hiddenAt" || match["$expr"].(bson.M)["$and"].(bson.A)[1].(bson.M)["$gt"] == nil {
			t.Fatal(stage)
		}
	}
}
