package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"movder-backend/config"
	"movder-backend/models"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// MatchRequest — Eşleşme kuyruğuna gönderilen mesaj
type MatchRequest struct {
	UserID    string `json:"userId"`
	Username  string `json:"username"`
	City      string `json:"city"`
	LocalOnly bool   `json:"localOnly"`
	TmdbID    int    `json:"tmdbId"`
	MovieName string `json:"movieName"`
	Timestamp int64  `json:"timestamp"`
}

// MatchResult — Eşleşme sonucu
type MatchResult struct {
	RoomID    string `json:"roomId"`
	User1ID   string `json:"user1Id"`
	User1Name string `json:"user1Name"`
	User2ID   string `json:"user2Id"`
	User2Name string `json:"user2Name"`
	TmdbID    int    `json:"tmdbId"`
	MovieName string `json:"movieName"`
}

// CandidatePool Redis sorted set tabanlı aday havuzu yöneticisi
type CandidatePool struct {
	mu           sync.RWMutex
	activePools  map[int]*sync.Map // tmdbID -> userID -> MatchRequest
	cleanupTimer *time.Ticker
	ctx          context.Context
	cancel       context.CancelFunc
	wg           sync.WaitGroup
}

var candidatePool *CandidatePool

// NewCandidatePool yeni bir aday havuzu oluşturur
func NewCandidatePool() *CandidatePool {
	ctx, cancel := context.WithCancel(context.Background())
	pool := &CandidatePool{
		activePools: make(map[int]*sync.Map),
		ctx:         ctx,
		cancel:      cancel,
	}

	// Periyodik temizlik başlat (her 30 saniyede bir)
	pool.cleanupTimer = time.NewTicker(30 * time.Second)
	pool.wg.Add(1)
	go pool.cleanupLoop()

	return pool
}

// cleanupLoop eski adayları temizler
func (p *CandidatePool) cleanupLoop() {
	defer p.wg.Done()

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-p.cleanupTimer.C:
			p.cleanup()
		}
	}
}

func candidateMember(req MatchRequest) string {
	data, _ := json.Marshal(req)
	return req.UserID + ":" + string(data)
}

func candidateMembers(members []string, userID string) []interface{} {
	var matches []interface{}
	for _, member := range members {
		if strings.HasPrefix(member, userID+":") {
			matches = append(matches, member)
		}
	}
	return matches
}

// Önceki aramalardan kalmış farklı zaman damgalı üyeleri de kaldır.
func removeCandidateMembers(key, userID string) error {
	members, err := config.RedisClient.ZRange(ctx, key, 0, -1).Result()
	if err != nil {
		return err
	}
	if matches := candidateMembers(members, userID); len(matches) > 0 {
		return config.RedisClient.ZRem(ctx, key, matches...).Err()
	}
	return nil
}

func (p *CandidatePool) cleanup() {
	threshold := time.Now().Add(-2 * time.Minute).Unix()
	p.mu.RLock()
	defer p.mu.RUnlock()
	for tmdbID, pool := range p.activePools {
		key := fmt.Sprintf("match_candidates:%d", tmdbID)
		if err := config.RedisClient.ZRemRangeByScore(ctx, key, "-inf", "("+strconv.FormatInt(threshold, 10)).Err(); err != nil {
			log.Printf("Aday temizliği başarısız: %v", err)
		}
		pool.Range(func(key, value interface{}) bool {
			if value.(MatchRequest).Timestamp < threshold {
				pool.CompareAndDelete(key, value)
			}
			return true
		})
	}
}

func (p *CandidatePool) AddCandidate(tmdbID int, req MatchRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := fmt.Sprintf("match_candidates:%d", tmdbID)
	if err := removeCandidateMembers(key, req.UserID); err != nil {
		return err
	}
	if err := config.RedisClient.ZAdd(ctx, key, redis.Z{Score: float64(req.Timestamp), Member: candidateMember(req)}).Err(); err != nil {
		return err
	}
	if p.activePools[tmdbID] == nil {
		p.activePools[tmdbID] = &sync.Map{}
	}
	p.activePools[tmdbID].Store(req.UserID, req)
	return config.RedisClient.Expire(ctx, key, 2*time.Minute).Err()
}

func (p *CandidatePool) RemoveCandidate(tmdbID int, userID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pool := p.activePools[tmdbID]; pool != nil {
		pool.Delete(userID)
	}
	if err := removeCandidateMembers(fmt.Sprintf("match_candidates:%d", tmdbID), userID); err != nil {
		log.Printf("Aday silinemedi: %v", err)
	}
}

// Tek bir tam üyeyi silen istek eşleşmeyi tamamlayabilir.
func claimCandidate(member string, remove func(string) (int64, error)) (bool, error) {
	n, err := remove(member)
	return err == nil && n == 1, err
}

// FindMatch üyeliği Redis'ten doğrular, güncel yerel kayıtları yeniden çözmez.
func (p *CandidatePool) FindMatch(tmdbID int, req MatchRequest, myUser *UserInfo) (*MatchResult, error) {
	p.mu.RLock()
	pool := p.activePools[tmdbID]
	p.mu.RUnlock()
	redisKey := fmt.Sprintf("match_candidates:%d", tmdbID)
	members, err := config.RedisClient.ZRange(ctx, redisKey, 0, -1).Result()
	if err != nil {
		return nil, err
	}
	userCol := config.GetCollection(config.DB, "users")
	myObjID, _ := primitive.ObjectIDFromHex(req.UserID)
	threshold := time.Now().Add(-2 * time.Minute).Unix()
	var matchedReq *MatchRequest
	for _, member := range members {
		id, data, ok := strings.Cut(member, ":")
		if !ok || id == req.UserID || id == "" {
			continue
		}
		var candidate MatchRequest
		if pool != nil {
			if cached, found := pool.Load(id); found {
				candidate = cached.(MatchRequest)
			}
		}
		if candidate.UserID == "" || candidateMember(candidate) != member {
			candidate = MatchRequest{}
			if json.Unmarshal([]byte(data), &candidate) != nil || candidate.UserID != id {
				continue
			}
		}
		if candidate.Timestamp < threshold {
			continue
		}
		if req.LocalOnly || candidate.LocalOnly {
			city := strings.TrimSpace(myUser.City)
			if city == "" || !strings.EqualFold(city, strings.TrimSpace(candidate.City)) {
				continue
			}
		}
		cancelKey := fmt.Sprintf("match_cancelled:%s:%d", id, tmdbID)
		if val, err := config.RedisClient.Get(ctx, cancelKey).Result(); val == "1" || (err != nil && err != redis.Nil) {
			continue
		}
		targetID, _ := primitive.ObjectIDFromHex(id)
		count, err := userCol.CountDocuments(ctx, bson.M{"$or": bson.A{
			bson.M{"_id": myObjID, "blocked_users": targetID},
			bson.M{"_id": targetID, "blocked_users": myObjID},
		}})
		if err != nil {
			return nil, err
		}
		if count > 0 {
			continue
		}

		// Aday aynı anda arayan rolünde de olabilir. Kendi arama kilidini paylaş.
		key := fmt.Sprintf("match_lock:%s:%d", id, tmdbID)
		locked, err := config.RedisClient.SetNX(ctx, key, time.Now().Unix(), 30*time.Second).Result()
		if err != nil {
			return nil, err
		}
		if !locked {
			continue
		}
		won, err := claimCandidate(member, func(value string) (int64, error) {
			return config.RedisClient.ZRem(ctx, redisKey, value).Result()
		})
		if !won {
			config.RedisClient.Del(ctx, key)
			if err != nil {
				return nil, err
			}
			continue
		}
		defer config.RedisClient.Del(ctx, key)
		matchedReq = &candidate
		break
	}
	if matchedReq == nil {
		return nil, nil
	}

	// Eşleşme oluştur
	roomID := primitive.NewObjectID().Hex()

	result := &MatchResult{
		RoomID:    roomID,
		User1ID:   req.UserID,
		User1Name: req.Username,
		User2ID:   matchedReq.UserID,
		User2Name: matchedReq.Username,
		TmdbID:    tmdbID,
		MovieName: req.MovieName,
	}

	// Her iki adayı da havuzdan kaldır
	p.RemoveCandidate(tmdbID, req.UserID)
	p.RemoveCandidate(tmdbID, matchedReq.UserID)

	// Redis'e eşleşmeyi kaydet
	answerJSON, _ := json.Marshal(result)
	config.RedisClient.Set(ctx, "chatroom:"+roomID, answerJSON, 4*time.Hour)
	config.RedisClient.Set(ctx, "user_match:"+matchedReq.UserID, answerJSON, 15*time.Second)

	// Eşleşen kullanıcıları aktif kuyruk listesinden kaldır (kuyruk bekleme sayısını doğru göstermek için)
	config.RedisClient.ZRem(ctx, "match_queue_active", fmt.Sprintf("%d:%s", tmdbID, req.UserID))
	config.RedisClient.ZRem(ctx, "match_queue_active", fmt.Sprintf("%d:%s", tmdbID, matchedReq.UserID))

	log.Printf("🎉 Eşleşme bulundu! %s ↔ %s (%s)", req.Username, matchedReq.Username, req.MovieName)

	return result, nil
}

// GetPoolSize havuzdaki aday sayısını döner
func (p *CandidatePool) GetPoolSize(tmdbID int) int {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if pool, ok := p.activePools[tmdbID]; ok {
		count := 0
		pool.Range(func(key, value interface{}) bool {
			count++
			return true
		})
		return count
	}
	return 0
}

// Stop havuzu durdurur
func (p *CandidatePool) Stop() {
	p.cancel()
	p.cleanupTimer.Stop()
	p.wg.Wait()
	log.Println("🛑 CandidatePool durduruldu")
}

// UserInfo kullanıcı bilgileri
type UserInfo struct {
	Username       string
	City           string
	UnmatchedUsers []primitive.ObjectID
}

var ctx = context.Background()

// InitCandidatePool aday havuzunu başlatır
func InitCandidatePool() {
	candidatePool = NewCandidatePool()
	log.Println("✅ CandidatePool başlatıldı")
}

// PublishMatchRequest — Eşleşme isteğini Redis havuzuna ekler (RabbitMQ yerine)
func PublishMatchRequest(req MatchRequest) error {
	// Redis'te kuyruk olduğunu bildir (toplam sayı için)
	config.RedisClient.ZAdd(ctx, "match_queue_active", redis.Z{
		Score:  float64(time.Now().Unix()),
		Member: fmt.Sprintf("%d:%s", req.TmdbID, req.UserID),
	})

	// Aday havuzuna ekle
	if candidatePool != nil {
		if err := candidatePool.AddCandidate(req.TmdbID, req); err != nil {
			return err
		}
	}

	log.Printf("🔍 Eşleşme isteği havuza eklendi: %s → %s (tmdbID: %d)", req.Username, req.MovieName, req.TmdbID)
	return nil
}

// CheckForMatch — Redis havuzunda eşleşme arar (RabbitMQ polling yerine)
func CheckForMatch(userId string, tmdbID int, localOnly bool) (*MatchResult, error) {
	// Lock kontrolü
	lockKey := fmt.Sprintf("match_lock:%s:%d", userId, tmdbID)
	ok, err := config.RedisClient.SetNX(ctx, lockKey, time.Now().Unix(), 30*time.Second).Result()
	if err != nil {
		return nil, err
	} else if !ok {
		log.Printf("🔁 match already in progress userId=%s tmdbId=%d", userId, tmdbID)
		return nil, nil
	}
	defer config.RedisClient.Del(ctx, lockKey)

	// Önce bana bir eşleşme gelmiş mi kontrol et
	myMatchKey := fmt.Sprintf("user_match:%s", userId)
	if matchData, err := config.RedisClient.Get(ctx, myMatchKey).Result(); err == nil {
		var result MatchResult
		if err := json.Unmarshal([]byte(matchData), &result); err == nil {
			// User1 ve User2'yi swap et (frontend beklentisi)
			swapped := MatchResult{
				RoomID:    result.RoomID,
				User1ID:   result.User2ID,
				User1Name: result.User2Name,
				User2ID:   result.User1ID,
				User2Name: result.User1Name,
				TmdbID:    result.TmdbID,
				MovieName: result.MovieName,
			}
			return &swapped, nil
		}
	}

	// Kullanıcı bilgilerini al
	userCol := config.GetCollection(config.DB, "users")
	myObjID, _ := primitive.ObjectIDFromHex(userId)

	var myUser UserInfo
	err = userCol.FindOne(ctx, bson.M{"_id": myObjID}).Decode(&myUser)
	if err != nil {
		log.Printf("⚠️ Kullanıcı bilgisi alınamadı: %s", userId)
		return nil, err
	}

	// İzleme durumunu al
	watchKey := fmt.Sprintf("watching:%s", userId)
	data, _ := config.RedisClient.Get(ctx, watchKey).Result()
	var myStatus struct {
		MovieName string `json:"movieName"`
	}
	if data != "" {
		json.Unmarshal([]byte(data), &myStatus)
		// TTL'i tazele
		config.RedisClient.Expire(ctx, watchKey, 15*time.Minute)
	}

	// Eşleşme isteği oluştur
	req := MatchRequest{
		UserID:    userId,
		Username:  myUser.Username,
		City:      myUser.City,
		LocalOnly: localOnly,
		TmdbID:    tmdbID,
		MovieName: myStatus.MovieName,
		Timestamp: time.Now().Unix(),
	}

	// Redis havuzunda eşleşme ara
	if candidatePool != nil {
		result, err := candidatePool.FindMatch(tmdbID, req, &myUser)
		if err != nil {
			log.Printf("⚠️ Eşleşme hatası: %v", err)
			return nil, err
		}
		if result != nil {
			// Aktif listeden kaldır
			config.RedisClient.ZRem(ctx, "match_queue_active", fmt.Sprintf("%d:%s", tmdbID, userId))
			return result, nil
		}
		// Havuzda eşleşme yok, RabbitMQ'ya düş
	} else {
		log.Printf("⚠️ Candidate pool başlatılmamış, RabbitMQ'ya yönlendiriliyor")
	}

	// Eşleşme yok, kendini havuza ekle
	return nil, PublishMatchRequest(req)
}

// CancelMatchRequest — Eşleşme aramasını iptal eder
func CancelMatchRequest(userId string, tmdbID int) error {
	// İptal işareti koy
	cancelKey := fmt.Sprintf("match_cancelled:%s:%d", userId, tmdbID)
	if err := config.RedisClient.Set(ctx, cancelKey, "1", 2*time.Minute).Err(); err != nil {
		log.Printf("⚠️ match cancel marker set failed userId=%s tmdbId=%d err=%v", userId, tmdbID, err)
	}

	// Havuzdan kaldır
	if candidatePool != nil {
		candidatePool.RemoveCandidate(tmdbID, userId)
	}

	// Aktif listeden kaldır
	config.RedisClient.ZRem(ctx, "match_queue_active", fmt.Sprintf("%d:%s", tmdbID, userId))

	log.Printf("🛑 Eşleşme araması iptal edildi: %s (tmdbID: %d)", userId, tmdbID)
	return nil
}

// GetTotalQueueCount — Aktif eşleşme arayan kullanıcı sayısını döner
func GetTotalQueueCount() (int, error) {
	// Süresi dolmuşları temizle
	minScore := "-inf"
	maxScore := strconv.FormatInt(time.Now().Add(-1*time.Minute).Unix(), 10)
	config.RedisClient.ZRemRangeByScore(ctx, "match_queue_active", minScore, maxScore)

	count, err := config.RedisClient.ZCard(ctx, "match_queue_active").Result()
	if err != nil {
		return 0, err
	}
	return int(count), nil
}

// AcceptMatchAndGetRoom — Kullanıcı eşleşmeyi kabul ettiğinde çağrılır
func AcceptMatchAndGetRoom(userId, roomID, targetUserId string) (map[string]interface{}, error) {
	// Kabul işareti koy
	acceptKey := fmt.Sprintf("accept:%s:%s", roomID, userId)
	if err := config.RedisClient.Set(ctx, acceptKey, "1", 10*time.Minute).Err(); err != nil {
		return nil, err
	}

	// Karşı tarafın kabulünü kontrol et
	targetAcceptKey := fmt.Sprintf("accept:%s:%s", roomID, targetUserId)
	targetVal, err := config.RedisClient.Get(ctx, targetAcceptKey).Result()
	bothAccepted := err == nil && targetVal == "1"

	if bothAccepted {
		finalRoomID, err := getOrCreateChatRoom(ctx, userId, targetUserId, roomID)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"bothAccepted": true,
			"roomId":       finalRoomID,
		}, nil
	}

	return map[string]interface{}{
		"bothAccepted": false,
		"roomId":       "",
	}, nil
}

// GetAcceptStatus — Kabul durumunu sorgular
func GetAcceptStatus(userId, roomID string) (map[string]interface{}, error) {
	// Red kontrolü
	rejectedKey := "rejected:" + roomID
	if val, err := config.RedisClient.Get(ctx, rejectedKey).Result(); err == nil && val == "1" {
		return map[string]interface{}{"bothAccepted": false, "rejected": true}, nil
	}

	// Oda bilgisini al
	chatroomKey := "chatroom:" + roomID
	roomData, err := config.RedisClient.Get(ctx, chatroomKey).Result()
	if err != nil {
		// NOT: Chatroom odası silindiyse "rejected" veya "timeout" olmuş demektir.
		// Bu durumda frontend'e rejected: true dönerek açık kalan pencerelerin kapanmasını sağlayalım!
		return map[string]interface{}{"bothAccepted": false, "rejected": true}, nil
	}

	var matchResult MatchResult
	if err := json.Unmarshal([]byte(roomData), &matchResult); err != nil {
		return map[string]interface{}{"bothAccepted": false, "rejected": true}, nil
	}

	// Target user ID
	targetUserId := matchResult.User2ID
	if targetUserId == userId {
		targetUserId = matchResult.User1ID
	}

	// Karşı tarafın kabul durumu
	targetAcceptKey := fmt.Sprintf("accept:%s:%s", roomID, targetUserId)
	targetVal, err := config.RedisClient.Get(ctx, targetAcceptKey).Result()
	if err != nil || targetVal != "1" {
		return map[string]interface{}{"bothAccepted": false}, nil
	}

	// İkisi de kabul etti
	finalRoomID, err := getOrCreateChatRoom(ctx, userId, targetUserId, roomID)
	if err != nil {
		return nil, err
	}

	return map[string]interface{}{
		"bothAccepted": true,
		"roomId":       finalRoomID,
	}, nil
}

// getOrCreateChatRoom — İki kullanıcı arasında sohbet odası oluşturur
func getOrCreateChatRoom(ctx context.Context, userId, targetUserId, fallbackRoomID string) (string, error) {
	col := config.GetCollection(config.DB, "chatrooms")

	// Önceki oda var mı kontrol et
	filter := bson.M{
		"$or": bson.A{
			bson.M{"user1Id": userId, "user2Id": targetUserId},
			bson.M{"user1Id": targetUserId, "user2Id": userId},
		},
	}

	var existing struct {
		RoomID string `bson:"roomId"`
		Status string `bson:"status"`
	}
	err := col.FindOne(ctx, filter).Decode(&existing)
	if err != nil && err != mongo.ErrNoDocuments {
		return "", err
	}
	if err == nil && existing.RoomID != "" {
		if existing.Status == "unmatched" {
			_, err = col.UpdateOne(ctx, bson.M{"roomId": existing.RoomID, "status": "unmatched"}, bson.M{
				"$set":   bson.M{"status": "matched", "updatedAt": time.Now()},
				"$unset": bson.M{"unmatchedBy": "", "unmatchedAt": ""},
			})
			if err != nil {
				return "", err
			}
		}
		return existing.RoomID, nil
	}

	// Yeni oluştur
	var movieName, posterUrl string
	var tmdbId int
	if roomData, err2 := config.RedisClient.Get(ctx, "chatroom:"+fallbackRoomID).Result(); err2 == nil {
		var matchResult MatchResult
		if errUnmarshal := json.Unmarshal([]byte(roomData), &matchResult); errUnmarshal == nil {
			movieName = matchResult.MovieName
			tmdbId = matchResult.TmdbID
		}
	}

	// Aynı kabulü ters kullanıcı sırasıyla tamamlayan iki istek aynı odayı bulur.
	filter["roomId"] = fallbackRoomID
	result, err := col.UpdateOne(ctx, filter, bson.M{"$setOnInsert": bson.M{
		"user1Id": userId, "user2Id": targetUserId, "movieName": movieName,
		"posterUrl": posterUrl, "createdAt": time.Now(),
	}}, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		// Yalnız aynı oda ve kullanıcı çifti gerçekten yazılmışsa başarı say.
		if lookupErr := col.FindOne(ctx, filter).Err(); lookupErr == nil {
			return fallbackRoomID, nil
		}
	}
	created, err := roomCreated(result, err)
	if err != nil {
		return "", err
	}
	if !created {
		return fallbackRoomID, nil
	}

	// Eşleşme geçmişini MongoDB'ye kaydet
	userCol := config.GetCollection(config.DB, "users")

	objId1, _ := primitive.ObjectIDFromHex(userId)
	objId2, _ := primitive.ObjectIDFromHex(targetUserId)

	matchTime := time.Now()

	// user1 için user2'yi kaydet
	historyItem1 := models.MatchHistoryItem{
		MatchedUserID: objId2,
		TmdbID:        tmdbId,
		MovieName:     movieName,
		MatchedAt:     matchTime,
	}
	userCol.UpdateOne(ctx,
		bson.M{"_id": objId1},
		bson.M{
			"$push": bson.M{
				"match_history": bson.M{
					"$each":     []interface{}{historyItem1},
					"$position": 0,
				},
			},
		},
	)

	// user2 için user1'i kaydet
	historyItem2 := models.MatchHistoryItem{
		MatchedUserID: objId1,
		TmdbID:        tmdbId,
		MovieName:     movieName,
		MatchedAt:     matchTime,
	}
	userCol.UpdateOne(ctx,
		bson.M{"_id": objId2},
		bson.M{
			"$push": bson.M{
				"match_history": bson.M{
					"$each":     []interface{}{historyItem2},
					"$position": 0,
				},
			},
		},
	)

	// Bildirimler oluştur
	user1, user2 := models.NewNotificationRecipient(), models.NewNotificationRecipient()
	err1 := userCol.FindOne(ctx, bson.M{"_id": objId1}).Decode(&user1)
	err2 := userCol.FindOne(ctx, bson.M{"_id": objId2}).Decode(&user2)
	if err1 != nil || err2 != nil {
		log.Printf("Eşleşme bildirim tercihleri okunamadı: %v / %v", err1, err2)
	}
	notifCol := config.GetCollection(config.DB, "notifications")
	messageStr1 := fmt.Sprintf("%s ile %s filmini izlerken eşleştiniz!", user2.Username, movieName)
	messageStr2 := fmt.Sprintf("%s ile %s filmini izlerken eşleştiniz!", user1.Username, movieName)

	var notifications []interface{}
	if err1 == nil && user1.Settings.AllowsMatch() {
		notifications = append(notifications,
			bson.M{
				"userId":    userId,
				"type":      "match",
				"senderId":  targetUserId,
				"title":     "Yeni Eşleşme",
				"message":   messageStr1,
				"avatar":    user2.AvatarURL,
				"isRead":    false,
				"createdAt": time.Now(),
			})
	}
	if err2 == nil && user2.Settings.AllowsMatch() {
		notifications = append(notifications, bson.M{
			"userId":    targetUserId,
			"type":      "match",
			"senderId":  userId,
			"title":     "Yeni Eşleşme",
			"message":   messageStr2,
			"avatar":    user1.AvatarURL,
			"isRead":    false,
			"createdAt": time.Now(),
		})
	}
	if len(notifications) > 0 {
		if _, err := notifCol.InsertMany(ctx, notifications); err != nil {
			log.Printf("Eşleşme bildirimi kaydedilemedi: %v", err)
		}
	}

	log.Printf("💬 Yeni sohbet odası kaydedildi: %s (%s ↔ %s)", fallbackRoomID, userId, targetUserId)
	return fallbackRoomID, nil
}

// RejectMatch — Eşleşmeyi reddeder
func RejectMatch(userId, roomID, targetUserId string) error {
	// Red işareti koy
	rejectedKey := "rejected:" + roomID
	config.RedisClient.Set(ctx, rejectedKey, "1", 30*time.Second)

	// Cache'leri temizle
	config.RedisClient.Del(ctx, "user_match:"+userId)
	config.RedisClient.Del(ctx, "user_match:"+targetUserId)
	config.RedisClient.Del(ctx, "accept:"+roomID+":"+userId)
	config.RedisClient.Del(ctx, "accept:"+roomID+":"+targetUserId)
	config.RedisClient.Del(ctx, "chatroom:"+roomID)

	log.Printf("🛑 Eşleşme reddedildi: %s vs %s", userId, targetUserId)
	return nil
}

// GetMatchPoolSize — Belirli bir filmin havuzundaki kişi sayısını döner
func GetMatchPoolSize(tmdbID int) int {
	if candidatePool != nil {
		return candidatePool.GetPoolSize(tmdbID)
	}
	return 0
}

// Geçmiş ve bildirimler yalnız odayı ekleyen isteğe aittir.
func roomCreated(result *mongo.UpdateResult, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	if result != nil && result.UpsertedCount == 1 {
		return true, nil
	}
	if result != nil && result.MatchedCount == 1 {
		return false, nil
	}
	return false, fmt.Errorf("sohbet odası oluşturulamadı")
}
