package usageconversation

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

type Manager struct {
	db   *sql.DB
	aead cipher.AEAD

	cacheMu      sync.Mutex
	cacheEnabled bool
	cacheUntil   time.Time

	queueMu sync.Mutex
	queue   chan Record
	started bool
	stopped bool
	stop    sync.Once
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
	clean   chan struct{}
}

// NewManager returns a disabled manager with a generic error when the key is
// unavailable. Existing deployments must still start while recording is off.
func NewManager(db *sql.DB, encryptionKeyHex string) (*Manager, error) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{db: db, queue: make(chan Record, 64), ctx: ctx, cancel: cancel, clean: make(chan struct{})}
	var err error
	m.aead, err = conversationCipher(encryptionKeyHex)
	return m, err
}

func (m *Manager) Settings(ctx context.Context) (Settings, error) {
	out := Settings{RetentionDays: RetentionDays}
	if m == nil || m.db == nil {
		return out, ErrUnavailable
	}
	var raw string
	err := m.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, SettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, settingsError(err)
	}
	out.Enabled = raw == "true" && m.aead != nil
	return out, nil
}

// Enabled is read once at request admission, with a short cross-node cache.
// Errors always turn recording off rather than affecting model requests.
func (m *Manager) Enabled(ctx context.Context) bool {
	if m == nil || m.db == nil || m.aead == nil {
		return false
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if time.Now().Before(m.cacheUntil) {
		return m.cacheEnabled
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	settings, err := m.Settings(readCtx)
	m.cacheEnabled = err == nil && settings.Enabled
	m.cacheUntil = time.Now().Add(time.Second)
	return m.cacheEnabled
}

func (m *Manager) UpdateSettings(ctx context.Context, enabled bool) (Settings, error) {
	out := Settings{Enabled: enabled, RetentionDays: RetentionDays}
	if m == nil || m.db == nil || enabled && m.aead == nil {
		return Settings{}, ErrUnavailable
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	_, err := m.db.ExecContext(ctx, `INSERT INTO settings (key,value,updated_at) VALUES ($1,$2,NOW())
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value,updated_at=EXCLUDED.updated_at`,
		SettingKey, strconv.FormatBool(enabled))
	m.cacheUntil = time.Time{}
	m.cacheEnabled = false
	if err != nil {
		return Settings{}, settingsError(err)
	}
	m.cacheEnabled, m.cacheUntil = enabled, time.Now().Add(time.Second)
	return out, nil
}

func (m *Manager) Start() {
	if m == nil {
		return
	}
	m.queueMu.Lock()
	defer m.queueMu.Unlock()
	if m.started || m.stopped {
		return
	}
	m.started = true
	m.wg.Add(3)
	for range 2 {
		go func() {
			defer m.wg.Done()
			for record := range m.queue {
				writeCtx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
				err := m.Save(writeCtx, record)
				cancel()
				if err != nil && m.ctx.Err() == nil {
					slog.Warn("usage conversation save failed")
				}
			}
		}()
	}
	go m.cleanupLoop()
}

// Enqueue is bounded and non-blocking; dropped bodies never block billing.
func (m *Manager) Enqueue(record Record) bool {
	if m == nil || m.aead == nil {
		return false
	}
	var err error
	record.Entry, err = boundEntry(record.Entry)
	if err != nil {
		return false
	}
	m.queueMu.Lock()
	defer m.queueMu.Unlock()
	if !m.started || m.stopped {
		return false
	}
	select {
	case m.queue <- record:
		return true
	default:
		return false
	}
}

// Stop is idempotent and allows at most five seconds for queued body writes.
func (m *Manager) Stop() {
	if m == nil {
		return
	}
	m.stop.Do(func() {
		m.queueMu.Lock()
		m.stopped = true
		close(m.queue)
		close(m.clean)
		m.queueMu.Unlock()
		done := make(chan struct{})
		go func() { m.wg.Wait(); close(done) }()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		}
		m.cancel()
	})
}

func (m *Manager) cleanupLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.clean:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
		for ctx.Err() == nil {
			n, err := m.CleanupExpired(ctx)
			if err != nil || n < 1000 {
				break
			}
		}
		cancel()
		select {
		case <-m.clean:
			return
		case <-ticker.C:
		}
	}
}
