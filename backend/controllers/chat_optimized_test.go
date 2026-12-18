package controllers

import (
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"reflect"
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

func TestRoomUserLookup(t *testing.T) {
	stages := chatRoomPipeline("u", nil)
	convert := stages[5]["$addFields"].(bson.M)["otherUserObjectId"].(bson.M)["$convert"].(bson.M)
	lookup := stages[6]["$lookup"].(bson.M)
	project := stages[8]["$project"].(bson.M)
	if _, ok := convert["onError"]; !ok || convert["input"] != "$otherUserId" || convert["to"] != "objectId" || lookup["localField"] != "otherUserObjectId" || lookup["foreignField"] != "_id" {
		t.Fatal(convert, lookup)
	}
	if project["otherUserId"] != 1 || project["username"] != "$otherUserData.username" || project["avatarUrl"] != "$otherUserData.avatar_url" {
		t.Fatal(project)
	}
}

func TestHiddenMessagePages(t *testing.T) {
	first := messagePageFilter("r", 10, 0, "")
	lower := bson.M{"timestamp": bson.M{"$gt": int64(10)}}
	if !reflect.DeepEqual(first["$and"], bson.A{lower}) {
		t.Fatal(first)
	}
	upper := bson.M{"timestamp": bson.M{"$lt": int64(15)}}
	for _, raw := range []string{"", "invalid"} {
		page := messagePageFilter("r", 10, 15, raw)
		if !reflect.DeepEqual(page["$and"], bson.A{lower, upper}) {
			t.Fatal(page)
		}
		bounds := page["$and"].(bson.A)
		var visible []int64
		for _, ts := range []int64{17, 15, 14, 11, 10, 9} {
			if ts > bounds[0].(bson.M)["timestamp"].(bson.M)["$gt"].(int64) && ts < bounds[1].(bson.M)["timestamp"].(bson.M)["$lt"].(int64) {
				visible = append(visible, ts)
			}
		}
		if !reflect.DeepEqual(visible, []int64{14, 11}) {
			t.Fatal(visible)
		}
	}
	id := primitive.NewObjectID()
	tied := messagePageFilter("r", 10, 15, id.Hex())
	sameSecond := bson.M{"timestamp": int64(15), "_id": bson.M{"$lt": id}}
	if !reflect.DeepEqual(tied["$and"], bson.A{lower, bson.M{"$or": bson.A{upper, sameSecond}}}) {
		t.Fatal(tied)
	}
}
