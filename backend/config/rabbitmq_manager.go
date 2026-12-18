package config

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// RabbitMQConfig RabbitMQ bağlantı yapılandırması
type RabbitMQConfig struct {
	URI             string
	ConnectionName  string
	MaxRetries      int
	RetryDelay      time.Duration
	PrefetchCount   int
	PublishTimeout  time.Duration
	ConsumerTimeout time.Duration
}

// defaultConfig varsayılan yapılandırma
var defaultConfig = RabbitMQConfig{
	URI:             "", // Runtime'da belirlenir
	ConnectionName:  "movder-connection",
	MaxRetries:      10,
	RetryDelay:      2 * time.Second,
	PrefetchCount:   10,
	PublishTimeout:  5 * time.Second,
	ConsumerTimeout: 30 * time.Second,
}

// getDefaultRabbitMQURI Docker veya local ortama göre URI döner
func getDefaultRabbitMQURI() string {
	rabbitHost := GetRabbitMQHost()
	rabbitUser := GetEnv("RABBITMQ_USER", "admin")
	rabbitPassword := GetEnv("RABBITMQ_PASSWORD", "rabbitpass123")
	rabbitPort := GetEnv("RABBITMQ_PORT", "5672")
	return fmt.Sprintf("amqp://%s:%s@%s:%s/", rabbitUser, rabbitPassword, rabbitHost, rabbitPort)
}

// RabbitMQManager RabbitMQ bağlantı ve kanal yönetimi
type RabbitMQManager struct {
	config          RabbitMQConfig
	conn            *amqp.Connection
	publishChannel  *amqp.Channel
	publishMu       sync.Mutex
	confirms        <-chan amqp.Confirmation
	consumeChannels map[string]*amqp.Channel
	mu              sync.RWMutex
	isConnected     bool
	closeChan       chan *amqp.Error
	wg              sync.WaitGroup
	ctx             context.Context
	cancel          context.CancelFunc
}

// RabbitMQManagerInstance global RabbitMQ Manager instance
var RabbitMQManagerInstance *RabbitMQManager

// NewRabbitMQManager yeni bir RabbitMQ Manager oluşturur
func NewRabbitMQManager(config ...RabbitMQConfig) *RabbitMQManager {
	cfg := defaultConfig
	if len(config) > 0 {
		cfg = config[0]
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &RabbitMQManager{
		config:          cfg,
		consumeChannels: make(map[string]*amqp.Channel),
		closeChan:       make(chan *amqp.Error, 1),
		ctx:             ctx,
		cancel:          cancel,
	}
}

// Connect RabbitMQ'ya bağlanır
func (m *RabbitMQManager) Connect() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.connectLocked(max(1, m.config.MaxRetries), 0)
}

// Çağıran m.mu yazma kilidini tutar.
func (m *RabbitMQManager) connectLocked(attempts int, dialTimeout time.Duration) error {
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if m.conn != nil && !m.conn.IsClosed() {
		log.Println("✅ RabbitMQ zaten bağlı")
		return nil
	}

	var conn *amqp.Connection
	var err error

	cfg := amqp.Config{Locale: "en_US"}
	if dialTimeout > 0 {
		cfg.Dial = amqp.DefaultDial(dialTimeout)
	}
	for attempt := 1; attempt <= attempts; attempt++ {
		conn, err = amqp.DialConfig(m.config.URI, cfg)
		if err == nil {
			log.Printf("✅ RabbitMQ bağlantısı kuruldu (deneme %d)", attempt)
			break
		}

		log.Printf("⚠️ RabbitMQ bağlantı denemesi %d/%d başarısız: %v",
			attempt, attempts, err)

		if attempt < attempts {
			select {
			case <-m.ctx.Done():
				return fmt.Errorf("bağlantı iptal edildi")
			case <-time.After(m.config.RetryDelay):
			}
		}
	}

	if err != nil {
		return fmt.Errorf("RabbitMQ'ya bağlanılamadı: %w", err)
	}

	m.conn = conn
	m.isConnected = true

	// Publish channel oluştur
	if err := m.setupPublishChannel(); err != nil {
		_ = conn.Close()
		m.isConnected = false
		return err
	}

	// DLX ve retry queue'ları oluştur
	if err := m.setupDeadLetterExchange(); err != nil {
		log.Printf("⚠️ DLX kurulumu başarısız: %v", err)
		// DLX kurulumu başarısız olsa da devam edebilir
	}

	// Kilit altındayken GetPublishChannel üzerinden tekrar kilit alma.
	if _, err := declareCSVImportQueue(m.publishChannel); err != nil {
		_ = conn.Close()
		m.isConnected = false
		return fmt.Errorf("CSV Import kuyruğu oluşturulamadı: %w", err)
	}
	return nil
}

// setupPublishChannel publish için ayrı bir channel oluşturur
func (m *RabbitMQManager) setupPublishChannel() error {
	ch, err := m.conn.Channel()
	if err != nil {
		return fmt.Errorf("publish channel oluşturulamadı: %w", err)
	}

	// Publisher confirms etkinleştir
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return fmt.Errorf("publisher confirm: %w", err)
	}

	// QoS ayarla (prefetch)
	if err := ch.Qos(m.config.PrefetchCount, 0, false); err != nil {
		log.Printf("⚠️ QoS ayarlanamadı: %v", err)
	}

	m.confirms = ch.NotifyPublish(make(chan amqp.Confirmation, 1))
	m.publishChannel = ch
	log.Println("✅ Publish channel oluşturuldu")

	return nil
}

// setupDeadLetterExchange DLX ve retry queue'ları kurar
func (m *RabbitMQManager) setupDeadLetterExchange() error {
	ch, err := m.conn.Channel()
	if err != nil {
		return fmt.Errorf("DLX channel oluşturulamadı: %w", err)
	}
	defer ch.Close()

	// Dead Letter Exchange oluştur
	err = ch.ExchangeDeclare(
		"movder.dlx", // exchange adı
		"direct",     // exchange tipi
		true,         // durable
		false,        // autoDelete
		false,        // internal
		false,        // noWait
		nil,          // arguments
	)
	if err != nil {
		return fmt.Errorf("DLX oluşturulamadı: %w", err)
	}

	// Dead letter queue oluştur
	_, err = ch.QueueDeclare(
		"movder.dlq", // queue adı
		true,         // durable
		false,        // autoDelete
		false,        // exclusive
		false,        // noWait
		amqp.Table{ // arguments
			"x-dead-letter-exchange": "movder.dlx",
		},
	)
	if err != nil {
		return fmt.Errorf("DLQ oluşturulamadı: %w", err)
	}

	for _, key := range deadLetterKeys() {
		if err := ch.QueueBind("movder.dlq", key, "movder.dlx", false, nil); err != nil {
			return fmt.Errorf("DLQ bind %s: %w", key, err)
		}
	}
	log.Println("✅ DLX ve DLQ kuruldu")
	return nil
}

// GetPublishChannel publish için channel döner
func (m *RabbitMQManager) GetPublishChannel() (*amqp.Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.conn == nil || m.conn.IsClosed() {
		// İstek yolunda açılış tekrarlarını ve uzun bağlantı beklemesini kullanma.
		if err := m.connectLocked(1, 2*time.Second); err != nil {
			return nil, err
		}
	} else if m.publishChannel == nil || m.publishChannel.IsClosed() {
		if err := m.setupPublishChannel(); err != nil {
			return nil, err
		}
	}
	return m.publishChannel, nil
}

// GetConsumeChannel consume için ayrı bir channel döner
func (m *RabbitMQManager) GetConsumeChannel(consumerID string) (*amqp.Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.conn == nil || m.conn.IsClosed() {
		return nil, amqp.ErrClosed
	}

	// Mevcut channel'ı kontrol et
	if ch, ok := m.consumeChannels[consumerID]; ok && !ch.IsClosed() {
		return ch, nil
	}

	// Yeni channel oluştur
	ch, err := m.conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("consume channel oluşturulamadı: %w", err)
	}

	// QoS ayarla (prefetch - sadece bir mesaj alınsın)
	if err := ch.Qos(1, 0, false); err != nil {
		log.Printf("⚠️ QoS ayarlanamadı: %v", err)
	}

	m.consumeChannels[consumerID] = ch
	log.Printf("✅ Consume channel oluşturuldu: %s", consumerID)

	return ch, nil
}

// CloseConsumeChannel consume channel'ı kapatır
func (m *RabbitMQManager) CloseConsumeChannel(consumerID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if ch, ok := m.consumeChannels[consumerID]; ok {
		ch.Close()
		delete(m.consumeChannels, consumerID)
		log.Printf("🔌 Consume channel kapatıldı: %s", consumerID)
	}
}

// Publish mesaj publish eder
func (m *RabbitMQManager) Publish(exchange, routingKey string, body []byte, options ...PublishOption) error {

	opts := &PublishOptions{}
	for _, opt := range options {
		opt(opts)
	}

	// Headers'a DLX bilgisi ekle
	headers := amqp.Table{}
	if opts.Headers != nil {
		for k, v := range opts.Headers {
			headers[k] = v
		}
	}
	headers["x-retry-count"] = 0

	return m.publishConfirmed(exchange, routingKey, amqp.Publishing{
		ContentType:  "application/json",
		Body:         body,
		DeliveryMode: amqp.Persistent,
		Headers:      headers,
		MessageId:    opts.MessageID,
		Timestamp:    time.Now()})
}

// PublishWithConfirm publisher confirm ile publish eder
func (m *RabbitMQManager) PublishWithConfirm(exchange, routingKey string, body []byte) error {

	return m.publishConfirmed(exchange, routingKey, amqp.Publishing{
		ContentType:   "application/json",
		Body:          body,
		DeliveryMode:  amqp.Persistent,
		CorrelationId: fmt.Sprintf("%d", time.Now().UnixNano())})
}

// DeclareQueue kuyruk declare eder
func (m *RabbitMQManager) DeclareQueue(name string, durable, autoDelete bool, args amqp.Table) (amqp.Queue, error) {
	ch, err := m.GetPublishChannel()
	if err != nil {
		return amqp.Queue{}, err
	}

	q, err := ch.QueueDeclare(
		name,
		durable,
		autoDelete,
		false,
		false,
		args,
	)
	if err != nil {
		return amqp.Queue{}, fmt.Errorf("kuyruk declare edilemedi: %w", err)
	}

	return q, nil
}

// DeclareQueueWithDLX DLX ile kuyruk declare eder
func (m *RabbitMQManager) DeclareQueueWithDLX(name, exchangeName, routingKey string) (amqp.Queue, error) {
	ch, err := m.GetPublishChannel()
	if err != nil {
		return amqp.Queue{}, err
	}

	args := amqp.Table{
		"x-dead-letter-exchange":    "movder.dlx",
		"x-dead-letter-routing-key": "movder.dead",
	}

	q, err := ch.QueueDeclare(
		name,
		false, // durable - geçici eşleşme verisi
		true,  // autoDelete
		false,
		false,
		args,
	)
	if err != nil {
		return amqp.Queue{}, fmt.Errorf("kuyruk declare edilemedi: %w", err)
	}

	// Kuyruğu exchange'e bağla
	err = ch.QueueBind(
		name,
		routingKey,
		exchangeName,
		false,
		nil,
	)
	if err != nil {
		return amqp.Queue{}, fmt.Errorf("kuyruk bind edilemedi: %w", err)
	}

	return q, nil
}

const csvDeadKey = "csv_import.dead"

func deadLetterKeys() []string { return []string{"movder.dead", csvDeadKey} }

func retryConsumer(ctx context.Context, delay time.Duration, run func() error) {
	for ctx.Err() == nil {
		err := run()
		if ctx.Err() != nil {
			return
		}
		log.Printf("Tüketici bağlantısı kesildi, yeniden denenecek: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// Consume her kopuşta tek bir yeni tüketici kurar.
func (m *RabbitMQManager) Consume(queue, consumerID string, handler func(amqp.Delivery) bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ctx.Err(); err != nil {
		return err
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		retryConsumer(m.ctx, max(m.config.RetryDelay, time.Second), func() error {
			if _, err := m.GetPublishChannel(); err != nil {
				return err
			}
			ch, err := m.GetConsumeChannel(consumerID)
			if err != nil {
				return err
			}
			defer m.CloseConsumeChannel(consumerID)
			msgs, err := ch.Consume(queue, consumerID, false, false, false, false, nil)
			if err != nil {
				return err
			}
			for {
				select {
				case <-m.ctx.Done():
					return m.ctx.Err()
				case msg, ok := <-msgs:
					if !ok {
						return amqp.ErrClosed
					}
					if handler(msg) {
						err = msg.Ack(false)
					} else {
						err = msg.Nack(false, false)
					}
					if err != nil {
						return err
					}
				}
			}
		})
	}()
	return nil
}

// Stop tüm tüketici ve bağlantıları durdurur
func (m *RabbitMQManager) Stop() {
	log.Println("🛑 RabbitMQ Manager durduruluyor...")

	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()

	m.mu.Lock()
	defer m.mu.Unlock()

	// Tüketici channel'ları kapat
	for id, ch := range m.consumeChannels {
		ch.Close()
		delete(m.consumeChannels, id)
	}

	// Publish channel kapat
	if m.publishChannel != nil {
		m.publishChannel.Close()
		m.publishChannel = nil
	}

	// Bağlantıyı kapat
	if m.conn != nil {
		m.conn.Close()
		m.conn = nil
	}

	m.isConnected = false
	log.Println("🔌 RabbitMQ bağlantıları kapatıldı")
}

// IsConnected bağlantı durumunu döner
func (m *RabbitMQManager) IsConnected() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isConnected && m.conn != nil && !m.conn.IsClosed()
}

// GetConnectionName bağlantı adını döner
func (m *RabbitMQManager) GetConnectionName() string {
	return m.config.ConnectionName
}

// InitRabbitMQManager RabbitMQ Manager'ı başlatır
func InitRabbitMQManager() {
	// Docker veya local için uygun URI oluştr
	defaultURI := getDefaultRabbitMQURI()
	uri := GetEnv("RABBITMQ_URI", defaultURI)

	log.Printf("[DEBUG] RabbitMQ bağlanıyor: host=%s", GetRabbitMQHost())

	RabbitMQManagerInstance = NewRabbitMQManager(RabbitMQConfig{
		URI:             uri,
		ConnectionName:  "movder-main",
		MaxRetries:      10,
		RetryDelay:      2 * time.Second,
		PrefetchCount:   10,
		PublishTimeout:  5 * time.Second,
		ConsumerTimeout: 30 * time.Second,
	})

	if err := RabbitMQManagerInstance.Connect(); err != nil {
		log.Printf("❌ RabbitMQ Manager başlatılamadı: %v", err)
		RabbitConn, RabbitChannel = nil, nil
		return
	}

	// Eski global değişkenleri de ayarla (geriye dönük uyumluluk)
	RabbitConn = RabbitMQManagerInstance.conn
	RabbitChannel = RabbitMQManagerInstance.publishChannel
}

// PublishOptions publish seçenekleri
type PublishOptions struct {
	MessageID string
	Headers   map[string]interface{}
}

// PublishOption publish seçeneği
type PublishOption func(*PublishOptions)

func declareCSVImportQueue(ch *amqp.Channel) (amqp.Queue, error) {
	args := amqp.Table{
		"x-dead-letter-exchange":    "movder.dlx",
		"x-dead-letter-routing-key": csvDeadKey,
	}

	return ch.QueueDeclare("csv_import_queue", true, false, false, false, args)
}

// WithMessageID mesaj ID'si ekler
func WithMessageID(id string) PublishOption {
	return func(o *PublishOptions) {
		o.MessageID = id
	}
}

// WithHeaders headers ekler
func WithHeaders(headers map[string]interface{}) PublishOption {
	return func(o *PublishOptions) {
		o.Headers = headers
	}
}

// Eski fonksiyonlar - geriye dönük uyumluluk için
// Bu fonksiyonlar RabbitMQManagerInstance kullanır

// DeclareMatchQueue eşleşme kuyruğu declare eder
func (m *RabbitMQManager) DeclareMatchQueue(tmdbID int) (amqp.Queue, error) {
	queueName := fmt.Sprintf("match_queue_%d", tmdbID)

	args := amqp.Table{
		"x-dead-letter-exchange":    "movder.dlx",
		"x-dead-letter-routing-key": "movder.dead",
	}

	return m.DeclareQueue(queueName, false, true, args)
}

// EnsureMatchQueue eşleşme kuyruğunun var olduğundan emin olur
func EnsureMatchQueue(tmdbID int) error {
	if RabbitMQManagerInstance == nil {
		return fmt.Errorf("RabbitMQ Manager başlatılmadı")
	}

	_, err := RabbitMQManagerInstance.DeclareMatchQueue(tmdbID)
	return err
}

// Kanal başına tek dinleyici ve aynı anda tek bekleyen yayın.
func (m *RabbitMQManager) publishConfirmed(exchange, key string, msg amqp.Publishing) error {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	ch, err := m.GetPublishChannel()
	if err != nil {
		return err
	}
	m.mu.RLock()
	confirms := m.confirms
	current := ch == m.publishChannel
	m.mu.RUnlock()
	if !current {
		return amqp.ErrClosed
	}
	ctx, cancel := context.WithTimeout(m.ctx, m.config.PublishTimeout)
	defer cancel()
	tag := ch.GetNextPublishSeqNo()
	if err := ch.PublishWithContext(ctx, exchange, key, false, false, msg); err != nil {
		return fmt.Errorf("yayın başarısız: %w", err)
	}
	err = waitConfirm(ctx, confirms, tag)
	if ctx.Err() != nil {
		// Geç ACK için tamponda yer kalsın. Aynı kanala ikinci yayın gönderme.
		m.mu.Lock()
		if m.publishChannel == ch {
			m.publishChannel = nil
			m.confirms = nil
		}
		m.mu.Unlock()
		go ch.Close()
	}
	return err
}

func waitConfirm(ctx context.Context, confirms <-chan amqp.Confirmation, tag uint64) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case result, ok := <-confirms:
			if !ok {
				return amqp.ErrClosed
			}
			// Zaman aşımına uğrayan önceki yayının geç gelen onayı.
			if result.DeliveryTag < tag {
				continue
			}
			if result.DeliveryTag != tag || !result.Ack {
				return fmt.Errorf("yayın onaylanmadı: %d", tag)
			}
			return nil
		}
	}
}
