package config

import (
	"go.mongodb.org/mongo-driver/bson"
	"reflect"
	"testing"
)

func TestFavoriteBackfill(t *testing.T) {
	stages := favoriteCandidates()
	match := stages[0]["$match"].(bson.M)
	if !reflect.DeepEqual(match["$or"], bson.A{bson.M{"name": "Favori Filmler"}, bson.M{"isFavorite": true}}) {
		t.Fatal(match)
	}
	if !reflect.DeepEqual(stages[1]["$sort"], bson.D{{Key: "createdAt", Value: 1}, {Key: "_id", Value: 1}}) {
		t.Fatal(stages)
	}
	group := stages[2]["$group"].(bson.M)
	if group["_id"] != "$userId" || group["oldest"].(bson.M)["$first"] != "$_id" || group["hasFavorite"].(bson.M)["$max"] != "$isFavorite" || stages[3]["$match"].(bson.M)["hasFavorite"].(bson.M)["$ne"] != true {
		t.Fatal(stages)
	}
	idx := favoriteIndex()
	if !*idx.Options.Unique || idx.Keys.(bson.D)[0].Key != "userId" || idx.Options.PartialFilterExpression.(bson.M)["isFavorite"] != true {
		t.Fatal(idx)
	}
}
