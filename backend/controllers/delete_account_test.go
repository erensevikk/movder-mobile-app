package controllers

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	"movder-backend/config"
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestAccountDeleteFilters(t *testing.T) {
	id, list := primitive.NewObjectID(), primitive.NewObjectID()
	ops := accountDeleteFilters(id, []interface{}{list})
	if ops[0].collection != "list_items" {
		t.Fatal("Liste öğeleri listelerden önce temizlenmeli")
	}
	want := map[string]bson.M{
		"list_items":      {"listId": bson.M{"$in": []interface{}{list}}},
		"lists":           {"userId": id.Hex()},
		"friend_requests": {"$or": bson.A{bson.M{"from": id}, bson.M{"to": id}}},
		"notifications":   {"$or": bson.A{bson.M{"userId": id.Hex()}, bson.M{"senderId": id.Hex()}}},
		"import_jobs":     {"userId": id.Hex()},
	}
	for _, op := range ops {
		if !reflect.DeepEqual(want[op.collection], op.filter) {
			t.Errorf("Beklenmeyen silme işlemi: %s %v", op.collection, op.filter)
		}
		delete(want, op.collection)
	}
	if len(want) != 0 {
		t.Fatalf("Eksik işlemler: %v", want)
	}
	filter := accountDeleteFilters(id, nil)[0].filter
	raw, err := bson.Marshal(filter)
	if err != nil || bson.Raw(raw).Lookup("listId", "$in").Type != bson.TypeArray {
		t.Fatal("Listesiz hesapta $in boş dizi olmalı")
	}
}

// Redis komutlarını ağa çıkmadan kaydet.
type accountRedisHook struct {
	commands []string
	err      error
}

func (h *accountRedisHook) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *accountRedisHook) ProcessHook(redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error {
		switch c := cmd.(type) {
		case *redis.StringCmd:
			c.SetVal(`{"tmdbId":42}`)
		case *redis.ScanCmd:
			if c.Args()[1] == "match_queue_active" {
				c.SetVal([]string{"42:user", "123"}, 0)
			} else {
				c.SetVal([]string{"user:json", "123"}, 0)
			}
		default:
			h.commands = append(h.commands, cmd.String())
		}
		return nil
	}
}

func (h *accountRedisHook) ProcessPipelineHook(redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(_ context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			h.commands = append(h.commands, cmd.String())
		}
		return h.err
	}
}

func TestAccountRedis(t *testing.T) {
	prev := config.RedisClient
	client := redis.NewClient(&redis.Options{})
	config.RedisClient = client
	t.Cleanup(func() { config.RedisClient = prev; client.Close() })
	h := &accountRedisHook{}
	client.AddHook(h)
	clean := func() error {
		return clearAccountRedis(context.Background(), "user", []interface{}{"room"})
	}
	if err := clean(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"srem movie:42:watchers user: 0",
		"zrem match_candidates:42 user:json: 0",
		"del match_cancelled:user:42 match_lock:user:42: 0",
		"zrem match_queue_active 42:user: 0",
		"srem watching:active_users user: 0",
		"del watching:user chat:hidden:user user_match:user: 0",
		"del chatroom:room accept:room:user: 0",
	}
	if !reflect.DeepEqual(h.commands, want) {
		t.Errorf("Beklenmeyen Redis komutları: %q", h.commands)
	}
	h.err = errors.New("redis error")
	if !errors.Is(clean(), h.err) {
		t.Fatal("Redis hatası yutuldu")
	}
}

func TestAccountRooms(t *testing.T) {
	uid := primitive.NewObjectID().Hex()
	filter, update := accountRoomUpdate(uid)
	want := bson.M{"$or": bson.A{bson.M{"user1Id": uid}, bson.M{"user2Id": uid}}}
	if !reflect.DeepEqual(filter, want) {
		t.Fatal("Odanın her iki tarafı da kontrol edilmeli")
	}
	set := update["$set"].(bson.M)
	if set["status"] != "unmatched" || set["unmatchedBy"] != uid || set["unmatchedAt"] == nil {
		t.Fatal("Oda silinmeden eşleşme sonlandırılmalı")
	}
}

func TestAccountRelationUpdate(t *testing.T) {
	id := primitive.NewObjectID()
	filter, update := accountRelationUpdate(id)
	// Arkadaş olmadan engelleyen veya eşleşmeyi kaldıran kullanıcılar da seçilmeli.
	want := bson.M{"$or": bson.A{
		bson.M{"friends": id}, bson.M{"blocked_users": id}, bson.M{"unmatched_users": id},
	}}
	if !reflect.DeepEqual(filter, want) {
		t.Errorf("Eksik ilişki filtresi: %v", filter)
	}
	want = bson.M{"$pull": bson.M{"friends": id, "blocked_users": id, "unmatched_users": id}}
	if !reflect.DeepEqual(update, want) {
		t.Errorf("Yalnız silinen ObjectID üç diziden de çıkarılmalı: %v", update)
	}
}
