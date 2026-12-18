package models

import (
	"go.mongodb.org/mongo-driver/bson"
	"testing"
)

func TestNotificationDefaults(t *testing.T) {
	for _, tc := range []struct {
		doc         bson.M
		push, match bool
	}{
		{bson.M{}, true, true},
		{bson.M{"notification_settings": bson.M{"match_alerts": false}}, true, false},
		{bson.M{"notification_settings": bson.M{"push_enabled": false, "match_alerts": true}}, false, false},
	} {
		raw, err := bson.Marshal(tc.doc)
		if err != nil {
			t.Fatal(err)
		}
		r := NewNotificationRecipient()
		if err := bson.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		if r.Settings.PushEnabled != tc.push || r.Settings.AllowsMatch() != tc.match || !r.Settings.MessageAlerts || !r.Settings.FriendAlerts {
			t.Fatal(tc, r)
		}
	}
}
