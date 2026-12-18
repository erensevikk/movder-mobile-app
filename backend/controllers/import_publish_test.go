package controllers

import (
	"errors"
	"go.mongodb.org/mongo-driver/bson"
	"testing"
	"time"
)

func TestImportPublishResult(t *testing.T) {
	now := time.Now()
	if code, update := importPublishResult(nil, now); code != 202 || update != nil {
		t.Fatal(code, update)
	}
	code, update := importPublishResult(errors.New("NACK"), now)
	set := update["$set"].(bson.M)
	if code != 503 || set["status"] != "failed" || set["updatedAt"] != now {
		t.Fatal(code, update)
	}
}
