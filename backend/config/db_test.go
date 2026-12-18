package config

import (
	"go.mongodb.org/mongo-driver/bson"
	"reflect"
	"testing"
)

func TestUniqueListMovie(t *testing.T) {
	idx := listItemUniqueIndex()
	if !reflect.DeepEqual(idx.Keys, bson.D{{Key: "listId", Value: 1}, {Key: "tmdbId", Value: 1}}) || idx.Options.Unique == nil || !*idx.Options.Unique || idx.Options.Name == nil {
		t.Fatal(idx)
	}
}
