package config

import (
	"context"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"movder-backend/models"
	"time"
)

// Başlangıçta, HTTP istekleri kabul edilmeden önce ayarlanır.
var favoriteListsReady bool

func FavoriteListsReady() bool { return favoriteListsReady }

func favoriteIndex() mongo.IndexModel {
	return mongo.IndexModel{Keys: bson.D{{Key: "userId", Value: 1}}, Options: options.Index().SetName("one_favorite_per_user").SetUnique(true).SetPartialFilterExpression(bson.M{"isFavorite": true})}
}

func favoriteCandidates() []bson.M {
	return []bson.M{
		{"$match": bson.M{"$or": bson.A{bson.M{"name": models.FavoriteListName}, bson.M{"isFavorite": true}}}},
		{"$sort": bson.D{{Key: "createdAt", Value: 1}, {Key: "_id", Value: 1}}},
		{"$group": bson.M{"_id": "$userId", "oldest": bson.M{"$first": "$_id"}, "hasFavorite": bson.M{"$max": "$isFavorite"}}},
		{"$match": bson.M{"hasFavorite": bson.M{"$ne": true}}},
	}
}

func PrepareFavoriteLists() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	lists := GetCollection(DB, "lists")
	if _, err := lists.Indexes().CreateOne(ctx, favoriteIndex()); err != nil {
		return err
	}
	if err := backfillFavorites(ctx, lists, GetCollection(DB, "migrations")); err != nil {
		return err
	}
	favoriteListsReady = true
	return nil
}

func backfillFavorites(ctx context.Context, lists, markers *mongo.Collection) error {
	marker := bson.M{"_id": "favorite_lists_v1"}
	if err := markers.FindOne(ctx, marker).Err(); err != mongo.ErrNoDocuments {
		return err
	}
	cur, err := lists.Aggregate(ctx, favoriteCandidates(), options.Aggregate().SetAllowDiskUse(true).SetCollation(&options.Collation{Locale: "simple"}))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var row struct {
			Owner  string             `bson:"_id"`
			Oldest primitive.ObjectID `bson:"oldest"`
		}
		if err := cur.Decode(&row); err != nil {
			return err
		}
		filter := bson.M{"_id": row.Oldest, "userId": row.Owner, "name": models.FavoriteListName, "isFavorite": bson.M{"$ne": true}}
		if _, err := lists.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"isFavorite": true}}, options.Update().SetCollation(&options.Collation{Locale: "simple"})); err != nil {
			return err
		}
	}
	if err := cur.Err(); err != nil {
		return err
	}
	// Yalnız tüm yazmalar başarılıysa tamamlandı olarak işaretle.
	_, err = markers.UpdateOne(ctx, marker, bson.M{"$setOnInsert": bson.M{"completedAt": time.Now()}}, options.Update().SetUpsert(true))
	return err
}
