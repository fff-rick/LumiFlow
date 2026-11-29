package gift_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/example/live-platform/internal/auth"
	"github.com/example/live-platform/internal/commerceapi"
	"github.com/example/live-platform/internal/gift"
	"github.com/example/live-platform/internal/room"
	mysql "github.com/go-sql-driver/mysql"
)

type testGiftRooms struct{}

func (testGiftRooms) Get(context.Context, int64) (room.Room, error) {
	return room.Room{ID: 9, AnchorID: 11, Status: room.StatusLiving}, nil
}
func (testGiftRooms) IsBanned(context.Context, int64, int64) (bool, error) { return false, nil }

func TestMySQLGiftRecoveryAndConcurrentRetries(t *testing.T) {
	dsn := os.Getenv("GIFT_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set GIFT_TEST_MYSQL_DSN for a test MySQL with CREATE/DROP DATABASE privileges; an isolated database is created")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName, cfg.ParseTime, cfg.MultiStatements = "", true, true
	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	name := fmt.Sprintf("gift_g01_test_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE `"+name+"`"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := admin.ExecContext(cleanup, "DROP DATABASE `"+name+"`"); err != nil {
			t.Errorf("drop isolated test database: %v", err)
		}
	})
	cfg.DBName = name
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var version string
	if err := db.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	t.Logf("isolated MySQL version=%s", version)
	for _, migration := range []string{"002_m2.sql", "003_m4.sql", "004_m5.sql"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "migrations", migration))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("apply %s: %v", migration, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO wallets(user_id,balance,version,updated_at) VALUES(7,1000,0,NOW(3)) ON DUPLICATE KEY UPDATE balance=1000`); err != nil {
		t.Fatal(err)
	}
	repository := gift.NewRepository(db)
	service := gift.NewService(repository, testGiftRooms{}, nil, gift.Config{}, "live.gift.v1")
	tokens := auth.NewTokenManager("g01-integration-test-secret", time.Minute)
	token, _, err := tokens.Issue(7)
	if err != nil {
		t.Fatal(err)
	}
	api := commerceapi.New(commerceapi.Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Tokens: tokens, Gifts: service}).Handler()
	var dropped atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if dropped.CompareAndSwap(false, true) {
			recorder := httptest.NewRecorder()
			api.ServeHTTP(recorder, r)
			if recorder.Code != http.StatusOK {
				t.Errorf("first response status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			// The real Commerce handler has committed MySQL before its HTTP response is lost.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	send := func(requestID, body string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/rooms/9/gifts", strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", requestID)
		return client.Do(req)
	}
	const body = `{"gift_id":1,"count":1,"expected_user_id":7}`
	if response, err := send("request-response-lost", body); err == nil {
		_ = response.Body.Close()
		t.Fatal("expected the committed HTTP response to be lost")
	}
	first, err := repository.ByRequestID(ctx, "request-response-lost")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response, err := send("request-response-lost", body)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = response.Body.Close() }()
			var replay gift.SendResult
			err = json.NewDecoder(response.Body).Decode(&replay)
			if err != nil || response.StatusCode != http.StatusOK || !replay.IdempotentReplay || replay.Order.OrderNo != first.OrderNo {
				t.Errorf("replay=%+v err=%v", replay, err)
			}
		}()
	}
	wg.Wait()
	if _, err := db.ExecContext(ctx, `UPDATE gifts SET status=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if replay, err := service.Send(ctx, 9, 7, 1, 1, "request-response-lost"); err != nil || !replay.IdempotentReplay || replay.Order.OrderNo != first.OrderNo {
		t.Fatalf("offline replay=%+v err=%v", replay, err)
	}
	for _, rejection := range []struct{ body, code string }{
		{`{"gift_id":1,"count":2,"expected_user_id":7}`, "IDEMPOTENCY_CONFLICT"},
		{`{"gift_id":1,"count":1,"expected_user_id":8}`, "GIFT_USER_CHANGED"},
	} {
		response, err := send("request-response-lost", rejection.body)
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Code string `json:"code"`
		}
		err = json.NewDecoder(response.Body).Decode(&result)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != http.StatusConflict || result.Code != rejection.code {
			t.Fatalf("rejection status=%d code=%s err=%v", response.StatusCode, result.Code, err)
		}
	}
	var orders, transactions, events, balance int
	for query, target := range map[string]*int{
		"SELECT COUNT(*) FROM gift_orders":                                             &orders,
		"SELECT COUNT(*) FROM wallet_transactions WHERE user_id=7 AND biz_type='GIFT'": &transactions,
		"SELECT COUNT(*) FROM outbox_events":                                           &events,
		"SELECT balance FROM wallets WHERE user_id=7":                                  &balance,
	} {
		if err := db.QueryRowContext(ctx, query).Scan(target); err != nil {
			t.Fatal(err)
		}
	}
	if orders != 1 || transactions != 1 || events != 1 || balance != 900 {
		t.Fatalf("orders=%d transactions=%d events=%d balance=%d", orders, transactions, events, balance)
	}
	t.Logf("after lost HTTP response, 8 concurrent retries, offline replay and conflicts: orders=%d transactions=%d outbox=%d balance=%d", orders, transactions, events, balance)
	if _, err := db.ExecContext(ctx, `UPDATE gifts SET status=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if next, err := service.Send(ctx, 9, 7, 1, 1, "request-new-intent"); err != nil || next.IdempotentReplay || next.Order.OrderNo == first.OrderNo {
		t.Fatalf("new intent=%+v err=%v", next, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT
        (SELECT COUNT(*) FROM gift_orders),
        (SELECT COUNT(*) FROM wallet_transactions WHERE user_id=7 AND biz_type='GIFT'),
        (SELECT COUNT(*) FROM outbox_events),
        (SELECT balance FROM wallets WHERE user_id=7)`).Scan(&orders, &transactions, &events, &balance); err != nil {
		t.Fatal(err)
	}
	if orders != 2 || transactions != 2 || events != 2 || balance != 800 {
		t.Fatalf("new intent: orders=%d transactions=%d outbox=%d balance=%d", orders, transactions, events, balance)
	}
	t.Logf("after a new intent: orders=%d transactions=%d outbox=%d balance=%d", orders, transactions, events, balance)
}
