package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"movder-backend/config"
	"movder-backend/models"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/crypto/bcrypt"
)

type registerRequest struct {
	Username  string `json:"username" binding:"required,min=3,max=30"`
	Email     string `json:"email" binding:"required,email"`
	Password  string `json:"password" binding:"required,min=6"`
	City      string `json:"city" binding:"required"`
	BirthDate string `json:"birthDate" binding:"required"`
}

func (r registerRequest) user() models.User {
	return models.User{
		Username: r.Username, Email: r.Email, Password: r.Password,
		City: r.City, BirthDate: r.BirthDate,
		NotificationSettings: models.DefaultNotificationSettings(),
	}
}

// RegisterUser — Kullanıcı kaydı
// Input doğrulama: Gin binding tag'leri (required, email, min, max)
// Güvenlik: bcrypt ile şifre hash'leme, email tekrarı kontrolü
func RegisterUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var input registerRequest
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz veri: " + err.Error()})
			return
		}

		user := input.user()
		userCollection := config.GetCollection(config.DB, "users")

		// 2. Kullanıcı adı / email tekrarı kontrolü (tek seferde tüm hataları dön)
		var existingUser models.User
		usernameTaken := userCollection.FindOne(ctx, bson.M{"username": user.Username}).Decode(&existingUser) == nil
		emailTaken := userCollection.FindOne(ctx, bson.M{"email": user.Email}).Decode(&existingUser) == nil

		if usernameTaken || emailTaken {
			fields := make([]string, 0, 2)
			if usernameTaken {
				fields = append(fields, "username")
			}
			if emailTaken {
				fields = append(fields, "email")
			}

			log.Printf("[REGISTER] duplicate precheck -> username=%t email=%t fields=%v usernameValue=%s emailValue=%s", usernameTaken, emailTaken, fields, user.Username, user.Email)
			c.JSON(http.StatusConflict, gin.H{
				"error":  "Kullanıcı adı veya e-posta zaten kullanımda!",
				"fields": fields,
			})
			return
		}

		// 4. Şifreyi bcrypt ile hash'le
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(user.Password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Şifre işlenemedi!"})
			return
		}
		user.Password = string(hashedPassword)

		// 5. ID ve zaman damgası ata
		user.ID = primitive.NewObjectID()
		user.CreatedAt = time.Now()

		// 6. Veritabanına yaz
		_, err = userCollection.InsertOne(ctx, user)
		if err != nil {
			if mongo.IsDuplicateKeyError(err) {
				errText := strings.ToLower(err.Error())
				log.Printf("[REGISTER] duplicate on insert -> err=%s", err.Error())
				if strings.Contains(errText, "username") {
					c.JSON(http.StatusConflict, gin.H{"error": "Kullanıcı adı zaten alınmış!", "field": "username"})
					return
				}
				if strings.Contains(errText, "email") {
					c.JSON(http.StatusConflict, gin.H{"error": "Bu e-posta adresi zaten kayıtlı!", "field": "email"})
					return
				}
				c.JSON(http.StatusConflict, gin.H{"error": "Kullanıcı adı veya e-posta zaten kullanımda!"})
				return
			}

			errText := strings.ToLower(err.Error())
			log.Printf("[REGISTER] insert validation/internal error -> err=%s", err.Error())
			if strings.Contains(errText, "birth_date") {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Doğum tarihi zorunlu.", "field": "birthDate"})
				return
			}
			if strings.Contains(errText, "city") {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Şehir zorunlu.", "field": "city"})
				return
			}

			c.JSON(http.StatusInternalServerError, gin.H{
				"error":  "Kullanıcı oluşturulamadı!",
				"detail": err.Error(),
			})
			return
		}

		// 7. Yeni kullanıcı için "Favori Filmler" listesini otomatik oluştur
		listColl := config.GetCollection(config.DB, "lists")
		_, listErr := listColl.InsertOne(ctx, models.List{
			UserID:      user.ID.Hex(),
			Name:        "Favori Filmler",
			Description: "Favori filmlerim",
			IsPublic:    true,
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
		})
		if listErr != nil {
			log.Printf("[REGISTER] Favori Filmler listesi olusturulamadi -> userId=%s err=%v", user.ID.Hex(), listErr)
			// Liste hatası kritik değil, kayıt yine de başarılı sayılır
		} else {
			log.Printf("[REGISTER] Favori Filmler listesi olusturuldu -> userId=%s", user.ID.Hex())
		}

		jwtSecret := config.MustJWTSecret()
		token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
			"userId":   user.ID.Hex(),
			"email":    user.Email,
			"username": user.Username,
			"exp":      time.Now().Add(24 * time.Hour).Unix(),
		})

		tokenString, err := token.SignedString([]byte(jwtSecret))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Token üretilemedi!"})
			return
		}

		log.Printf("[REGISTER] success response -> userId=%s tokenIncluded=true autoLoginReady=true", user.ID.Hex())
		c.JSON(http.StatusCreated, gin.H{
			"message":  "Kullanıcı başarıyla oluşturuldu!",
			"userId":   user.ID,
			"username": user.Username,
			"token":    tokenString,
		})
	}
}

// LoginUser — Kullanıcı girişi
// Identifier (kullanıcı adı veya e-posta) ile bulur, bcrypt ile şifreyi doğrular, JWT token üretir
func LoginUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var input models.LoginInput

		// 1. Input doğrulama
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz veri: " + err.Error()})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")

		// 2. Identifier'a göre email mi username mi karar ver
		//    @ karakteri varsa email olarak ara, yoksa username olarak ara
		var filter bson.M
		identifier := strings.TrimSpace(input.Identifier)
		if strings.Contains(identifier, "@") {
			filter = bson.M{"email": identifier}
			log.Printf("[LOGIN] email ile giriş denemesi -> identifier=%s", identifier)
		} else {
			filter = bson.M{"username": identifier}
			log.Printf("[LOGIN] username ile giriş denemesi -> identifier=%s", identifier)
		}

		var user models.User
		err := userCollection.FindOne(ctx, filter).Decode(&user)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Kullanıcı adı/e-posta veya şifre hatalı!"})
			return
		}

		// 3. Şifreyi doğrula
		err = bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(input.Password))
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Kullanıcı adı/e-posta veya şifre hatalı!"})
			return
		}

		// 4. JWT token üret
		jwtSecret := config.MustJWTSecret()
		token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
			"userId":   user.ID.Hex(),
			"email":    user.Email,
			"username": user.Username,
			"exp":      time.Now().Add(24 * time.Hour).Unix(),
		})

		tokenString, err := token.SignedString([]byte(jwtSecret))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Token üretilemedi!"})
			return
		}

		log.Printf("[LOGIN] success -> userId=%s username=%s", user.ID.Hex(), user.Username)
		c.JSON(http.StatusOK, gin.H{
			"message":  "Giriş başarılı!",
			"token":    tokenString,
			"userId":   user.ID,
			"username": user.Username,
		})
	}
}

// GetProfile — JWT ile korunan profil endpoint'i
func GetProfile() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")
		var user models.User
		err = userCollection.FindOne(ctx, bson.M{"_id": objectID}).Decode(&user)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Kullanıcı bulunamadı!"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"userId":             user.ID.Hex(),
			"username":           user.Username,
			"email":              user.Email,
			"city":               user.City,
			"birthDate":          user.BirthDate,
			"description":        user.Description,
			"avatarUrl":          user.AvatarURL,
			"coverUrl":           user.CoverURL,
			"letterboxdImported": user.LetterboxdImported,
			"watchHistory":       user.WatchHistory,
			"createdAt":          user.CreatedAt,
			"privacySettings":    userPrivacySettings(user),
		})
	}
}

// SearchUsers — username'e göre kullanıcı arar
func SearchUsers() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		userID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		query := strings.TrimSpace(c.Query("q"))
		if len(query) < 2 {
			c.JSON(http.StatusOK, gin.H{"users": []interface{}{}})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")
		var viewer models.User
		if err := userCollection.FindOne(ctx, bson.M{"_id": userID}).Decode(&viewer); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Kullanıcı bulunamadı!"})
			return
		}

		excludedIDs := append([]primitive.ObjectID{userID}, viewer.BlockedUsers...)
		filter := bson.M{
			"_id": bson.M{"$nin": excludedIDs},
			"username": bson.M{
				"$regex":   regexp.QuoteMeta(query),
				"$options": "i",
			},
			"blocked_users":                        bson.M{"$ne": userID},
			"privacy_settings.search_discoverable": bson.M{"$ne": false},
		}

		findOptions := options.Find().
			SetLimit(20).
			SetProjection(bson.M{"password": 0, "email": 0, "friends": 0, "blocked_users": 0}).
			SetSort(bson.M{"username": 1})

		cursor, err := userCollection.Find(ctx, filter, findOptions)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Kullanıcılar aranamadı"})
			return
		}
		defer cursor.Close(ctx)

		var users []bson.M
		if err := cursor.All(ctx, &users); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Kullanıcılar okunamadı"})
			return
		}

		for _, u := range users {
			if id, ok := u["_id"].(primitive.ObjectID); ok {
				u["userId"] = id.Hex()
				u["_id"] = id.Hex()
			}

			// Mongo'da snake_case (avatar_url) gelen alanı API cevabında camelCase (avatarUrl)
			// olarak da normalize et ki mobil taraf tutarlı anahtar ile okuyabilsin.
			if avatarURL, ok := u["avatar_url"]; ok {
				u["avatarUrl"] = avatarURL
			}
		}

		c.JSON(http.StatusOK, gin.H{"users": users})
	}
}

// GetUserProfile — Başka bir kullanıcının profilini döner (izleme durumu gizlilik kuralı ile)
func GetUserProfile() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		viewerIDHex := c.GetString("userId")
		viewerID, err := primitive.ObjectIDFromHex(viewerIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		targetIDHex := c.Param("targetId")
		targetID, err := primitive.ObjectIDFromHex(targetIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz hedef kullanıcı kimliği!"})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")

		var viewer models.User
		if err := userCollection.FindOne(ctx, bson.M{"_id": viewerID}).Decode(&viewer); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Kullanıcı bulunamadı!"})
			return
		}

		var target models.User
		if err := userCollection.FindOne(ctx, bson.M{"_id": targetID}).Decode(&target); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Hedef kullanıcı bulunamadı!"})
			return
		}

		isFriend := containsObjectID(viewer.Friends, targetID)
		isMatched := areUsersMatched(ctx, viewerIDHex, targetIDHex)
		privacy := userPrivacySettings(target)
		canSeeProfileDetails := canViewerSeeProfileDetails(viewerID, targetID, isFriend, privacy)
		canSeeWatching := canViewerSeeWatching(viewerIDHex, viewerID, targetID, isFriend, isMatched, privacy)

		response := gin.H{
			"userId":               target.ID.Hex(),
			"username":             target.Username,
			"avatarUrl":            target.AvatarURL,
			"isFriend":             isFriend,
			"isMatched":            isMatched,
			"privacySettings":      privacy,
			"canSeeProfileDetails": canSeeProfileDetails,
			"canSeeWatching":       canSeeWatching,
			"watching":             false,
		}

		if canSeeProfileDetails {
			response["city"] = target.City
			response["description"] = target.Description
			response["coverUrl"] = target.CoverURL
			response["createdAt"] = target.CreatedAt
			response["watchHistory"] = target.WatchHistory
			response["letterboxdImported"] = target.LetterboxdImported
		}

		if canSeeWatching {
			watchKey := fmt.Sprintf("watching:%s", target.ID.Hex())
			if data, err := config.RedisClient.Get(ctx, watchKey).Result(); err == nil {
				var status models.WatchStatus
				if jsonErr := json.Unmarshal([]byte(data), &status); jsonErr == nil {
					response["watching"] = true
					response["status"] = status
					response["watchingFor"] = fmt.Sprintf("%d dakika", int(time.Since(status.StartedAt).Minutes()))
				}
			}
		}

		c.JSON(http.StatusOK, response)
	}
}

func containsObjectID(list []primitive.ObjectID, target primitive.ObjectID) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func areUsersMatched(ctx context.Context, userA, userB string) bool {
	chatroomCol := config.GetCollection(config.DB, "chatrooms")
	filter := bson.M{
		"$and": bson.A{
			bson.M{"status": bson.M{"$ne": "unmatched"}},
			bson.M{
				"$or": bson.A{
					bson.M{"user1Id": userA, "user2Id": userB},
					bson.M{"user1Id": userB, "user2Id": userA},
				},
			},
		},
	}

	err := chatroomCol.FindOne(ctx, filter).Err()
	if err == mongo.ErrNoDocuments {
		log.Printf("[REDIS-KEYS-REFAC] areUsersMatched mongo result=false userA=%s userB=%s", userA, userB)
		return false
	}
	if err != nil {
		log.Printf("[REDIS-KEYS-REFAC] areUsersMatched mongo error userA=%s userB=%s err=%v", userA, userB, err)
		return false
	}

	log.Printf("[REDIS-KEYS-REFAC] areUsersMatched mongo result=true userA=%s userB=%s", userA, userB)
	return true
}

// BlockUser — Kullanıcıyı engeller
func BlockUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		userID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		targetIDHex := c.Param("targetId")
		targetID, err := primitive.ObjectIDFromHex(targetIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz hedef kullanıcı kimliği!"})
			return
		}

		if userID == targetID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Kendinizi engelleyemezsiniz"})
			return
		}

		userCol := config.GetCollection(config.DB, "users")

		// 1. BlockedUsers'a ekle ve arkadaşlıktan çıkar
		_, err = userCol.UpdateOne(ctx, bson.M{"_id": userID}, bson.M{
			"$addToSet": bson.M{"blocked_users": targetID},
			"$pull":     bson.M{"friends": targetID},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Kullanıcı engellenemedi"})
			return
		}

		// Karşı tarafın arkadaş listesinden de çıkar
		_, _ = userCol.UpdateOne(ctx, bson.M{"_id": targetID}, bson.M{
			"$pull": bson.M{"friends": userID},
		})

		// 2. Varsa pending arkadaşlık isteklerini sil
		friendReqCol := config.GetCollection(config.DB, "friend_requests")
		_, _ = friendReqCol.DeleteMany(ctx, bson.M{
			"$or": bson.A{
				bson.M{"from": userID, "to": targetID},
				bson.M{"from": targetID, "to": userID},
			},
		})

		// 3. Varsa o anki eşleşmeyi sonlandır (Oda bulunuyorsa websocket üzerinden unmatch yolla)
		notifyUnmatch(userIDHex, targetIDHex)

		c.JSON(http.StatusOK, gin.H{"message": "Kullanıcı engellendi"})
	}
}

// UnmatchUser — Eşleşmeyi İptal Eder (yalnızca aktif sohbeti koparır ve varsa arkadaşlığı siler)
func UnmatchUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		userID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		targetIDHex := c.Param("targetId")
		targetID, err := primitive.ObjectIDFromHex(targetIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz hedef kullanıcı kimliği!"})
			return
		}

		// 1. Arkadaşlıktan çıkar ve birbirini unmatched_users listesine ekle
		userCol := config.GetCollection(config.DB, "users")
		_, _ = userCol.UpdateOne(ctx, bson.M{"_id": userID}, bson.M{
			"$pull":     bson.M{"friends": targetID},
			"$addToSet": bson.M{"unmatched_users": targetID},
		})
		_, _ = userCol.UpdateOne(ctx, bson.M{"_id": targetID}, bson.M{
			"$pull":     bson.M{"friends": userID},
			"$addToSet": bson.M{"unmatched_users": userID},
		})

		// 2. Varsa pending istekleri sil
		friendReqCol := config.GetCollection(config.DB, "friend_requests")
		_, _ = friendReqCol.DeleteMany(ctx, bson.M{
			"$or": bson.A{
				bson.M{"from": userID, "to": targetID},
				bson.M{"from": targetID, "to": userID},
			},
		})

		// 3. Eşleşmeyi sonlandır ve odalara bildir
		notifyUnmatch(userIDHex, targetIDHex)

		c.JSON(http.StatusOK, gin.H{"message": "Eşleşme iptal edildi"})
	}
}

// notifyUnmatch, iki kullanıcının eğer aktif bir odası varsa oradaki websocketlere unmatch tipi mesaj yollar
func notifyUnmatch(u1, u2 string) {
	// Chatroom'u "unmatched" olarak işaretle
	ctx := context.Background()
	roomsCol := config.GetCollection(config.DB, "chatrooms")
	_, err := roomsCol.UpdateMany(ctx,
		bson.M{"$or": bson.A{
			bson.M{"user1Id": u1, "user2Id": u2},
			bson.M{"user1Id": u2, "user2Id": u1},
		}},
		bson.M{"$set": bson.M{
			"status":      "unmatched",
			"unmatchedBy": u1,
			"unmatchedAt": time.Now(),
		}},
	)

	if err != nil {
		log.Printf("Oda durumu değiştirilemedi: %v", err)
		return
	}
	roomID, err := findChatRoomIDBetweenUsers(ctx, u1, u2)
	if err != nil {
		if err != mongo.ErrNoDocuments {
			log.Printf("İptal edilen oda bulunamadı: %v", err)
		}
		return
	}
	event, key := unmatchEvent(roomID, u1)
	if key == "" {
		return
	}
	broadcastToRoom(event.RoomID, event)
	if err := config.RedisClient.Del(ctx, key).Err(); err != nil {
		log.Printf("Oda önbelleği silinemedi: %v", err)
	}
}

func unmatchEvent(roomID, sender string) (ChatMessage, string) {
	if roomID == "" {
		return ChatMessage{}, ""
	}
	return ChatMessage{Type: "unmatch", SenderID: sender, Content: "Eşleşme iptal edildi", Timestamp: time.Now().Unix(), RoomID: roomID}, "chatroom:" + roomID
}

// UpdateProfile — Kullanıcının profil bilgilerini (açıklama) ve profil fotoğrafını günceller
func UpdateProfile() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")

		// Description ve Avatar güncellemelerini al
		description := c.PostForm("description")

		file, err := c.FormFile("avatar")
		var avatarURL string
		if err == nil && file != nil {
			filename := fmt.Sprintf("%s_%s", userIDHex, file.Filename)
			savePath := "uploads/" + filename
			if err := c.SaveUploadedFile(file, savePath); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Fotoğraf kaydedilemedi"})
				return
			}
			avatarURL = "/uploads/" + filename
		}

		coverFile, coverErr := c.FormFile("cover")
		var coverURL string
		if coverErr == nil && coverFile != nil {
			filename := fmt.Sprintf("cover_%s_%s", userIDHex, coverFile.Filename)
			savePath := "uploads/" + filename
			if err := c.SaveUploadedFile(coverFile, savePath); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Kapak fotoğrafı kaydedilemedi"})
				return
			}
			coverURL = "/uploads/" + filename
		}

		updateFields := bson.M{}

		if _, ok := c.GetPostForm("description"); ok {
			updateFields["description"] = description
		}
		if avatarURL != "" {
			updateFields["avatar_url"] = avatarURL
		}
		if coverURL != "" {
			updateFields["cover_url"] = coverURL
		}
		// Kapak sil komutu
		if c.PostForm("delete_cover") == "true" {
			updateFields["cover_url"] = ""
		}

		if len(updateFields) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Güncellenecek veri bulunamadı"})
			return
		}

		_, err = userCollection.UpdateOne(ctx, bson.M{"_id": objectID}, bson.M{"$set": updateFields})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Profil güncellenemedi"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message":     "Profil başarıyla güncellendi",
			"description": description,
			"avatarUrl":   avatarURL,
			"coverUrl":    coverURL,
		})
	}
}

type UpdateAccountInput struct {
	Username string `json:"username" binding:"omitempty,min=3,max=30"`
	Email    string `json:"email" binding:"omitempty,email"`
	City     string `json:"city"`
}

type ChangePasswordInput struct {
	OldPassword string `json:"oldPassword" binding:"required"`
	NewPassword string `json:"newPassword" binding:"required,min=6"`
}

// UpdateAccountInfo — Kullanıcının hesap bilgilerini (username, email, city) günceller
func UpdateAccountInfo() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		var input UpdateAccountInput
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz veri: " + err.Error()})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")

		// Çakışma kontrolü (username veya email değişiyorsa)
		if input.Username != "" {
			var existing models.User
			err := userCollection.FindOne(ctx, bson.M{"username": input.Username, "_id": bson.M{"$ne": objectID}}).Decode(&existing)
			if err == nil {
				c.JSON(http.StatusConflict, gin.H{"error": "Kullanıcı adı zaten kullanımda!"})
				return
			}
		}
		if input.Email != "" {
			var existing models.User
			err := userCollection.FindOne(ctx, bson.M{"email": input.Email, "_id": bson.M{"$ne": objectID}}).Decode(&existing)
			if err == nil {
				c.JSON(http.StatusConflict, gin.H{"error": "E-posta adresi zaten kullanımda!"})
				return
			}
		}

		updateFields := bson.M{}
		if input.Username != "" {
			updateFields["username"] = input.Username
		}
		if input.Email != "" {
			updateFields["email"] = input.Email
		}
		if input.City != "" {
			updateFields["city"] = input.City
		}

		if len(updateFields) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Güncellenecek veri bulunamadı"})
			return
		}

		_, err = userCollection.UpdateOne(ctx, bson.M{"_id": objectID}, bson.M{"$set": updateFields})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Hesap bilgileri güncellenemedi"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "Hesap bilgileri başarıyla güncellendi"})
	}
}

// ChangePassword — Kullanıcının şifresini günceller
func ChangePassword() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		var input ChangePasswordInput
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz veri: " + err.Error()})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")

		var user models.User
		if err := userCollection.FindOne(ctx, bson.M{"_id": objectID}).Decode(&user); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Kullanıcı bulunamadı"})
			return
		}

		// Eski şifreyi doğrula
		if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(input.OldPassword)); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Mevcut şifre hatalı!"})
			return
		}

		// Yeni şifreyi hashle
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Şifre işlenemedi!"})
			return
		}

		_, err = userCollection.UpdateOne(ctx, bson.M{"_id": objectID}, bson.M{"$set": bson.M{"password": string(hashedPassword)}})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Şifre güncellenemedi"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "Şifre başarıyla güncellendi"})
	}
}

type accountDeleteFilter struct {
	collection string
	filter     bson.M
}

// Liste kimlikleri ve arkadaşlık istekleri ObjectID, diğer sahiplik alanları hex metindir.
func accountDeleteFilters(id primitive.ObjectID, lists []interface{}) []accountDeleteFilter {
	uid := id.Hex()
	if lists == nil {
		lists = bson.A{}
	}
	return []accountDeleteFilter{
		{"list_items", bson.M{"listId": bson.M{"$in": lists}}},
		{"lists", bson.M{"userId": uid}},
		{"friend_requests", bson.M{"$or": bson.A{bson.M{"from": id}, bson.M{"to": id}}}},
		{"notifications", bson.M{"$or": bson.A{bson.M{"userId": uid}, bson.M{"senderId": uid}}}},
		{"import_jobs", bson.M{"userId": uid}},
	}
}

func clearAccountRedis(ctx context.Context, uid string, rooms []interface{}) error {
	r := config.RedisClient
	watchKey := "watching:" + uid
	data, err := r.Get(ctx, watchKey).Bytes()
	if err != nil && err != redis.Nil {
		return err
	}
	if err == nil {
		var status models.WatchStatus
		if err := json.Unmarshal(data, &status); err != nil {
			return err
		}
		if err := r.SRem(ctx, fmt.Sprintf("movie:%d:watchers", status.TmdbID), uid).Err(); err != nil {
			return err
		}
	}

	pipe := r.Pipeline()
	// ZSCAN üye ve puanı dönüşümlü verir. Yalnız bu hesabın aktif aramalarını temizle.
	active := r.ZScan(ctx, "match_queue_active", 0, "*:"+uid, 100).Iterator()
	for active.Next(ctx) {
		member := active.Val()
		if !active.Next(ctx) {
			break
		}
		movie, _, _ := strings.Cut(member, ":")
		key := "match_candidates:" + movie
		candidates := r.ZScan(ctx, key, 0, uid+":*", 100).Iterator()
		for candidates.Next(ctx) {
			pipe.ZRem(ctx, key, candidates.Val())
			candidates.Next(ctx) // puan
		}
		if err := candidates.Err(); err != nil {
			return err
		}
		pipe.Del(ctx, "match_cancelled:"+uid+":"+movie, "match_lock:"+uid+":"+movie)
		pipe.ZRem(ctx, "match_queue_active", member)
	}
	if err := active.Err(); err != nil {
		return err
	}
	pipe.SRem(ctx, activeWatchingUsersKey, uid)
	pipe.Del(ctx, watchKey, "chat:hidden:"+uid, "user_match:"+uid)
	for _, value := range rooms {
		roomID, ok := value.(string)
		if !ok || roomID == "" {
			return fmt.Errorf("geçersiz sohbet odası kimliği")
		}
		pipe.Del(ctx, "chatroom:"+roomID, "accept:"+roomID+":"+uid)
	}
	_, err = pipe.Exec(ctx)
	return err
}

// DeleteAccount — Kullanıcı hesabını ve ilişkili tüm verileri siler
func DeleteAccount() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		if err := deleteAccountData(ctx, objectID); err != nil {
			log.Printf("Hesap temizliği tamamlanamadı: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Hesap silinemedi"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "Hesap başarıyla silindi"})
	}
}

func accountRoomUpdate(uid string) (bson.M, bson.M) {
	filter := bson.M{"$or": bson.A{bson.M{"user1Id": uid}, bson.M{"user2Id": uid}}}
	update := bson.M{"$set": bson.M{"status": "unmatched", "unmatchedBy": uid, "unmatchedAt": time.Now()}}
	return filter, update
}

func accountRelationUpdate(id primitive.ObjectID) (bson.M, bson.M) {
	var matches bson.A
	pull := bson.M{}
	for _, field := range []string{"friends", "blocked_users", "unmatched_users"} {
		matches = append(matches, bson.M{field: id})
		pull[field] = id
	}
	return bson.M{"$or": matches}, bson.M{"$pull": pull}
}

func deleteAccountData(ctx context.Context, id primitive.ObjectID) error {
	uid := id.Hex()
	users := config.GetCollection(config.DB, "users")
	rooms := config.GetCollection(config.DB, "chatrooms")
	roomFilter, roomUpdate := accountRoomUpdate(uid)
	roomIDs, err := rooms.Distinct(ctx, "roomId", roomFilter)
	if err != nil {
		return err
	}
	listIDs, err := config.GetCollection(config.DB, "lists").Distinct(ctx, "_id", bson.M{"userId": uid})
	if err != nil {
		return err
	}
	if err := clearAccountRedis(ctx, uid, roomIDs); err != nil {
		return err
	}

	// Arkadaş olmayan eşleşmeleri de kapat. Oda ve mesaj geçmişini koru.
	if _, err := rooms.UpdateMany(ctx, roomFilter, roomUpdate); err != nil {
		return err
	}
	for _, op := range accountDeleteFilters(id, listIDs) {
		if _, err := config.GetCollection(config.DB, op.collection).DeleteMany(ctx, op.filter); err != nil {
			return fmt.Errorf("%s: %w", op.collection, err)
		}
	}
	relationFilter, relationUpdate := accountRelationUpdate(id)
	if _, err := users.UpdateMany(ctx, relationFilter, relationUpdate); err != nil {
		return err
	}

	// Ana kaydı en son sil. Kısmi hata sonrası aynı işlem tekrarlanabilir.
	if _, err := users.DeleteOne(ctx, bson.M{"_id": id}); err != nil {
		return err
	}
	for _, value := range roomIDs {
		roomID, ok := value.(string)
		if ok {
			broadcastToRoom(roomID, ChatMessage{
				Type: "unmatch", SenderID: uid, RoomID: roomID,
				Content: "Eşleşme iptal edildi", Timestamp: time.Now().Unix(),
			})
		}
	}
	return nil
}

// GetBlockedUsers — Engellenen kullanıcıları getirir
func GetBlockedUsers() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")
		var user models.User
		if err := userCollection.FindOne(ctx, bson.M{"_id": objectID}).Decode(&user); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Kullanıcı bulunamadı"})
			return
		}

		if len(user.BlockedUsers) == 0 {
			c.JSON(http.StatusOK, gin.H{"blockedUsers": []interface{}{}})
			return
		}

		cursor, err := userCollection.Find(ctx, bson.M{"_id": bson.M{"$in": user.BlockedUsers}})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Kullanıcılar getirilemedi"})
			return
		}
		defer cursor.Close(ctx)

		var users []models.User
		if err := cursor.All(ctx, &users); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Kullanıcılar okunamadı"})
			return
		}

		var result []map[string]interface{}
		for _, u := range users {
			result = append(result, map[string]interface{}{
				"id":        u.ID.Hex(),
				"username":  u.Username,
				"avatarUrl": u.AvatarURL,
			})
		}

		c.JSON(http.StatusOK, gin.H{"blockedUsers": result})
	}
}

// UnblockUser — Kullanıcının engelini kaldırır
func UnblockUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		targetIDHex := c.Param("targetId")
		targetID, err := primitive.ObjectIDFromHex(targetIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz hedef kullanıcı kimliği!"})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")
		_, err = userCollection.UpdateOne(ctx, bson.M{"_id": objectID}, bson.M{"$pull": bson.M{"blocked_users": targetID}})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Engellenen kullanıcı kaldırılamadı"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "Kullanıcının engeli kaldırıldı"})
	}
}

// GetNotificationSettings — Kullanıcının mevcut bildirim ayarlarını getirir
func GetNotificationSettings() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		user := models.NewNotificationRecipient()
		userCollection := config.GetCollection(config.DB, "users")
		if err := userCollection.FindOne(ctx, bson.M{"_id": objectID}).Decode(&user); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Kullanıcı bulunamadı"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"notificationSettings": user.Settings})
	}
}

// UpdateNotificationSettings — Kullanıcının bildirim ayarlarını günceller
func UpdateNotificationSettings() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		objectID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		var input models.NotificationSettings
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz veri: " + err.Error()})
			return
		}

		userCollection := config.GetCollection(config.DB, "users")
		_, err = userCollection.UpdateOne(
			ctx,
			bson.M{"_id": objectID},
			bson.M{"$set": bson.M{"notification_settings": input}},
		)

		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Bildirim ayarları güncellenemedi"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message":              "Bildirim ayarları güncellendi",
			"notificationSettings": input,
		})
	}
}

// GetMatchHistory returns the match history of the current user with pagination.
// Supports ?page=1&limit=20
func GetMatchHistory() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		userIDHex := c.GetString("userId")
		userID, err := primitive.ObjectIDFromHex(userIDHex)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Geçersiz kullanıcı kimliği!"})
			return
		}

		pageStr := c.DefaultQuery("page", "1")
		limitStr := c.DefaultQuery("limit", "20")

		page := 1
		limit := 20
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
		}
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 50 {
			limit = l
		}

		userCollection := config.GetCollection(config.DB, "users")

		pipeline := mongo.Pipeline{
			bson.D{{"$match", bson.M{"_id": userID}}},
			bson.D{{"$unwind", "$match_history"}},
			bson.D{{"$sort", bson.M{"match_history.matched_at": -1}}},
			bson.D{{"$skip", (page - 1) * limit}},
			bson.D{{"$limit", limit}},
			bson.D{{"$lookup", bson.M{
				"from":         "users",
				"localField":   "match_history.matched_user_id",
				"foreignField": "_id",
				"as":           "matched_user_info",
			}}},
			bson.D{{"$unwind", bson.M{
				"path":                       "$matched_user_info",
				"preserveNullAndEmptyArrays": true,
			}}},
			bson.D{{"$project", bson.M{
				"_id":            0,
				"matchedUserId":  "$match_history.matched_user_id",
				"tmdbId":         "$match_history.tmdb_id",
				"movieName":      "$match_history.movie_name",
				"matchedAt":      "$match_history.matched_at",
				"username":       "$matched_user_info.username",
				"avatarUrl":      "$matched_user_info.avatar_url",
			}}},
		}

		cursor, err := userCollection.Aggregate(ctx, pipeline)
		if err != nil {
			log.Printf("[MatchHistory] Error aggregating: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Eşleşme geçmişi alınamadı."})
			return
		}
		defer cursor.Close(ctx)

		var results []bson.M
		if err := cursor.All(ctx, &results); err != nil {
			log.Printf("[MatchHistory] Error parsing: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Geçmiş verileri okunamadı."})
			return
		}

		if results == nil {
			results = []bson.M{}
		}

		for _, item := range results {
			if matchedID, ok := item["matchedUserId"].(primitive.ObjectID); ok {
				item["matchedUserId"] = matchedID.Hex()
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"page":  page,
			"limit": limit,
			"items": results,
		})
	}
}
