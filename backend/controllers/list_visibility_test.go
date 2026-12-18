package controllers

import (
	"testing"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"movder-backend/models"
)

func TestListVisibility(t *testing.T) {
	owner, other := primitive.NewObjectID(), primitive.NewObjectID()
	for _, visibility := range []string{"public", "friends_only"} {
		privacy := models.PrivacySettings{ProfileVisibility: visibility}
		for _, tc := range []struct {
			viewer       primitive.ObjectID
			friend       bool
			canSeePublic bool
		}{
			{owner, false, true},
			{other, true, true},
			{other, false, visibility == "public"},
		} {
			if canViewerSeeProfileDetails(tc.viewer, owner, tc.friend, privacy) != tc.canSeePublic {
				t.Errorf("%s: profil erişimi hatalı", visibility)
			}
			filter := visibleListsFilter(owner.Hex(), tc.viewer == owner)
			public, limited := filter["isPublic"]
			if filter["userId"] != owner.Hex() || limited != (tc.viewer != owner) || (limited && public != true) {
				t.Errorf("%s: beklenmeyen liste filtresi %v", visibility, filter)
			}
		}
	}
}
