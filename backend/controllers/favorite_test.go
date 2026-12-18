package controllers

import (
	"encoding/json"
	"go.mongodb.org/mongo-driver/bson"
	"movder-backend/models"
	"testing"
)

func TestFavoriteOwnedByServer(t *testing.T) {
	favorite := models.NewFavoriteList("me")
	if !favorite.IsFavorite || favorite.Name != "Favori Filmler" || favorite.UserID != "me" {
		t.Fatal(favorite)
	}
	for _, value := range []string{"true", "false"} {
		body := []byte(`{"name":"Favori Filmler","isFavorite":` + value + `,"userId":"other"}`)
		var create models.CreateListInput
		if err := json.Unmarshal(body, &create); err != nil {
			t.Fatal(err)
		}
		if list := ordinaryList("me", create); list.IsFavorite || list.UserID != "me" {
			t.Fatal(list)
		}
		var rename renameListInput
		if err := json.Unmarshal(body, &rename); err != nil {
			t.Fatal(err)
		}
		fields := rename.update()["$set"].(bson.M)
		if _, found := fields["isFavorite"]; found || len(fields) != 2 || fields["name"] != "Favori Filmler" {
			t.Fatal(fields)
		}
	}
}
