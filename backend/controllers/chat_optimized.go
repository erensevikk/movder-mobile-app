package controllers

import (
	"context"
	"log"
	"movder-backend/config"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// GetChatRoomsOptimized — Aggregation kullanan optimize edilmiş versiyon
// Bu fonksiyon N+1 query problemi çözer - tek aggregation ile tüm verileri alır
func GetChatRoomsOptimized() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		userId, ok := mustUserID(c)
		if !ok {
			return
		}

		roomsCol := config.GetCollection(config.DB, "chatrooms")

		hidden, err := config.RedisClient.HGetAll(ctx, "chat:hidden:"+userId).Result()
		if err != nil {
			errorResponse(c, http.StatusServiceUnavailable, "CHAT_HIDE_FAILED", "Gizlenen sohbetler okunamadı", nil)
			return
		}
		pipeline := chatRoomPipeline(userId, hidden)
		cursor, err := roomsCol.Aggregate(ctx, pipeline)
		if err != nil {
			log.Printf("⚠️ GetChatRoomsOptimized aggregation failed: %v", err)
			// Fallback to regular function
			GetChatRooms()(c)
			return
		}
		defer cursor.Close(ctx)

		var rooms []bson.M
		if err := cursor.All(ctx, &rooms); err != nil {
			log.Printf("⚠️ GetChatRoomsOptimized cursor.All failed: %v", err)
			GetChatRooms()(c)
			return
		}

		if len(rooms) == 0 {
			c.JSON(http.StatusOK, []map[string]interface{}{})
			return
		}

		result := make([]map[string]interface{}, 0, len(rooms))
		for _, room := range rooms {
			unreadCount := int64(0)
			if uc, ok := room["unreadCount"].(int32); ok {
				unreadCount = int64(uc)
			}

			otherUserId, _ := room["otherUserId"].(string)
			username, _ := room["username"].(string)
			avatarUrl, _ := room["avatarUrl"].(string)
			movieName, _ := room["movieName"].(string)
			posterUrl, _ := room["posterUrl"].(string)
			status, _ := room["status"].(string)
			unmatchedBy, _ := room["unmatchedBy"].(string)
			lastMessage, _ := room["lastMessage"].(string)
			lastSenderID, _ := room["lastSenderId"].(string)
			lastTimestamp, _ := room["lastTimestamp"].(int64)
			roomID, _ := room["roomId"].(string)
			if !roomVisible(hidden[roomID], lastTimestamp) {
				continue
			}
			if strings.TrimSpace(lastMessage) != "" && lastSenderID == userId {
				lastMessage = "Sen: " + lastMessage
			}

			entry := map[string]interface{}{
				"roomId":        room["roomId"],
				"targetUserId":  otherUserId,
				"username":      username,
				"avatarSeed":    otherUserId,
				"avatarUrl":     avatarUrl,
				"movieTitle":    movieName,
				"moviePoster":   posterUrl,
				"unreadCount":   unreadCount,
				"lastMessage":   lastMessage,
				"lastTimestamp": lastTimestamp,
				"lastSenderId":  lastSenderID,
				"status":        status,
				"unmatchedBy":   unmatchedBy,
			}
			result = append(result, entry)
		}

		log.Printf("🔎 GetChatRoomsOptimized success: userId=%s rooms=%d", userId, len(result))
		c.JSON(http.StatusOK, result)
	}
}

// GetChatMessagesPaginated — Limit ve cursor-based pagination destekli versiyon
// Bu fonksiyon tüm mesajları çekmek yerine sayfalama yapar
func GetChatMessagesPaginated() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		userId, ok := mustUserID(c)
		if !ok {
			return
		}

		roomID := c.Param("roomId")
		if strings.TrimSpace(roomID) == "" {
			errorResponse(c, http.StatusBadRequest, "INVALID_ROOM_ID", "Geçerli bir roomId gerekli", nil)
			return
		}

		// Pagination parametreleri
		limitStr := c.DefaultQuery("limit", "50")
		limit, err := strconv.Atoi(limitStr)
		if err != nil || limit <= 0 {
			limit = 50
		}
		if limit > 100 {
			limit = 100 // Max limit
		}

		// Cursor (timestamp bazlı)
		cursorStr := c.Query("cursor")
		var cursorTimestamp int64 = 0
		if cursorStr != "" {
			cursorTimestamp, err = strconv.ParseInt(cursorStr, 10, 64)
			if err != nil {
				cursorTimestamp = 0
			}
		}

		roomsCol := config.GetCollection(config.DB, "chatrooms")
		msgsCol := config.GetCollection(config.DB, "messages")

		// Oda yetkisi kontrolü
		var room struct {
			User1ID string `bson:"user1Id"`
			User2ID string `bson:"user2Id"`
		}
		err = roomsCol.FindOne(ctx, bson.M{
			"roomId": roomID,
			"$or": bson.A{
				bson.M{"user1Id": userId},
				bson.M{"user2Id": userId},
			},
		}).Decode(&room)
		if err != nil {
			errorResponse(c, http.StatusForbidden, "FORBIDDEN", "Bu odaya erişim yetkiniz yok", nil)
			return
		}

		// Mesajlar açıldığında read statüsünü güncelle
		markMessagesAsRead(roomID, userId)

		hidden, err := config.RedisClient.HGet(ctx, "chat:hidden:"+userId, roomID).Result()
		if err != nil && err != redis.Nil {
			errorResponse(c, http.StatusServiceUnavailable, "CHAT_HIDE_FAILED", "Gizleme zamanı okunamadı", nil)
			return
		}
		hideTS, _ := strconv.ParseInt(hidden, 10, 64)
		msgFilter := messagePageFilter(roomID, hideTS, cursorTimestamp, c.Query("cursorId"))

		// Sorgu seçenekleri: sıralı, limitli
		findOpts := options.Find().
			SetSort(bson.D{{Key: "timestamp", Value: -1}, {Key: "_id", Value: -1}}).
			SetLimit(int64(limit))

		cursor, err := msgsCol.Find(ctx, msgFilter, findOpts)
		if err != nil {
			errorResponse(c, http.StatusInternalServerError, "MESSAGES_QUERY_FAILED", "Mesajlar alınamadı", err.Error())
			return
		}
		defer cursor.Close(ctx)

		var messages []map[string]interface{}
		var lastTimestamp int64 = 0

		for cursor.Next(ctx) {
			var msg ChatMessage
			if err := cursor.Decode(&msg); err != nil {
				continue
			}

			messages = append(messages, map[string]interface{}{
				"_id":        msg.ID.Hex(),
				"roomId":     msg.RoomID,
				"senderId":   msg.SenderID,
				"receiverId": msg.ReceiverID,
				"senderName": msg.SenderName,
				"content":    msg.Content,
				"timestamp":  msg.Timestamp,
				"status":     msg.Status,
				"isMe":       msg.SenderID == userId,
			})

			if msg.Timestamp > lastTimestamp {
				lastTimestamp = msg.Timestamp
			}
		}

		if messages == nil {
			messages = []map[string]interface{}{}
		}

		// Sonraki sayfa için cursor döndür
		response := map[string]interface{}{
			"messages": messages,
			"hasMore":  len(messages) == limit,
		}

		// Cursor bilgisi (en eski mesajın timestamp'i)
		if len(messages) > 0 {
			oldestMsg := messages[len(messages)-1]
			if oldestTimestamp, ok := oldestMsg["timestamp"].(int64); ok {
				response["nextCursor"] = oldestTimestamp
			}
		}

		log.Printf("🔎 GetChatMessagesPaginated: roomId=%s userId=%s count=%d limit=%d cursor=%d",
			roomID, userId, len(messages), limit, cursorTimestamp)

		c.JSON(http.StatusOK, response)
	}
}

func roomVisible(raw string, last int64) bool {
	hiddenAt, _ := strconv.ParseInt(raw, 10, 64)
	return hiddenAt <= 0 || last > hiddenAt
}

func chatRoomPipeline(userId string, hidden map[string]string) []bson.M {
	var branches bson.A
	for id, raw := range hidden {
		if ts, err := strconv.ParseInt(raw, 10, 64); err == nil && ts > 0 {
			branches = append(branches, bson.M{"case": bson.M{"$eq": bson.A{"$roomId", id}}, "then": ts})
		}
	}
	var cutoff any = int64(0)
	if len(branches) > 0 {
		cutoff = bson.M{"$switch": bson.M{"branches": branches, "default": 0}}
	}
	return []bson.M{
		{
			"$match": bson.M{
				"$or": bson.A{
					bson.M{"user1Id": userId},
					bson.M{"user2Id": userId},
				},
			},
		},
		{
			"$addFields": bson.M{"hiddenAt": cutoff}},
		{"$lookup": bson.M{
			"from": "messages",
			"let":  bson.M{"roomId": "$roomId", "hiddenAt": "$hiddenAt"},
			"pipeline": []bson.M{
				{
					"$match": bson.M{
						"$expr": bson.M{"$and": bson.A{bson.M{"$eq": bson.A{"$roomId", "$$roomId"}}, bson.M{"$gt": bson.A{"$timestamp", "$$hiddenAt"}}}},
						"type":  "message",
					},
				},
				{"$sort": bson.M{"timestamp": -1}},
				{"$limit": 1},
				{
					"$project": bson.M{
						"content":   1,
						"timestamp": 1,
						"senderId":  1,
						"status":    1,
					},
				},
			},
			"as": "lastMessageData",
		},
		},
		{
			"$lookup": bson.M{
				"from": "messages",
				"let":  bson.M{"roomId": "$roomId", "hiddenAt": "$hiddenAt"},
				"pipeline": []bson.M{
					{
						"$match": bson.M{
							"$expr":    bson.M{"$and": bson.A{bson.M{"$eq": bson.A{"$roomId", "$$roomId"}}, bson.M{"$gt": bson.A{"$timestamp", "$$hiddenAt"}}}},
							"senderId": bson.M{"$ne": userId},
							"type":     "message",
							"status":   bson.M{"$in": bson.A{"sent", "delivered"}},
						},
					},
					{"$count": "count"},
				},
				"as": "unreadData",
			},
		},
		{
			"$addFields": bson.M{
				"otherUserId": bson.M{
					"$cond": bson.M{
						"if":   bson.M{"$eq": bson.A{"$user1Id", userId}},
						"then": "$user2Id",
						"else": "$user1Id",
					},
				},
			},
		},
		{
			"$addFields": bson.M{"otherUserObjectId": bson.M{"$convert": bson.M{
				"input": "$otherUserId", "to": "objectId", "onError": nil, "onNull": nil,
			}}},
		},
		{"$lookup": bson.M{
			"from":         "users",
			"localField":   "otherUserObjectId",
			"foreignField": "_id",
			"as":           "otherUserData",
		},
		},
		{
			"$unwind": bson.M{
				"path":                       "$otherUserData",
				"preserveNullAndEmptyArrays": true,
			},
		},
		{
			"$project": bson.M{
				"roomId":        1,
				"otherUserId":   1,
				"username":      "$otherUserData.username",
				"avatarUrl":     "$otherUserData.avatar_url",
				"movieName":     1,
				"posterUrl":     1,
				"status":        1,
				"unmatchedBy":   1,
				"lastMessage":   bson.M{"$arrayElemAt": bson.A{"$lastMessageData.content", 0}},
				"lastTimestamp": bson.M{"$arrayElemAt": bson.A{"$lastMessageData.timestamp", 0}},
				"lastSenderId":  bson.M{"$arrayElemAt": bson.A{"$lastMessageData.senderId", 0}},
				"unreadCount":   bson.M{"$arrayElemAt": bson.A{"$unreadData.count", 0}},
			},
		},
		{"$sort": bson.M{"lastTimestamp": -1}},
	}

}

// cursor sayısal kalır. cursorId önceki sayfanın son mesajının isteğe bağlı _id değeridir.
func messagePageFilter(room string, hidden, cursor int64, cursorID string) bson.M {
	filter := bson.M{"roomId": room, "type": "message"}
	var conditions bson.A
	if hidden > 0 {
		conditions = append(conditions, bson.M{"timestamp": bson.M{"$gt": hidden}})
	}
	if cursor > 0 {
		before := bson.M{"timestamp": bson.M{"$lt": cursor}}
		if id, err := primitive.ObjectIDFromHex(cursorID); err == nil {
			before = bson.M{"$or": bson.A{before, bson.M{"timestamp": cursor, "_id": bson.M{"$lt": id}}}}
		}
		conditions = append(conditions, before)
	}
	if len(conditions) > 0 {
		filter["$and"] = conditions
	}
	return filter
}
