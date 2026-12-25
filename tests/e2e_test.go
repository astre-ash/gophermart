package tests_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/astre-ash/gophermart/internal/app"
	"github.com/astre-ash/gophermart/internal/auth"
	"github.com/astre-ash/gophermart/internal/clients/accrual"
	"github.com/astre-ash/gophermart/internal/config"
	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/logger"
	"github.com/astre-ash/gophermart/internal/service"
	"github.com/astre-ash/gophermart/internal/storage/postgres"
	httpapi "github.com/astre-ash/gophermart/internal/transport/http"
	"github.com/astre-ash/gophermart/internal/worker"
	"github.com/astre-ash/gophermart/migrations"
)

func TestGophermartE2E_Integration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URI")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URI is not set; skipping E2E integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(ctx, dsn)
	require.NoError(t, err)
	require.NoError(t, postgres.Migrate(ctx, pool, migrations.FS))

	suffix := time.Now().UnixNano()
	orderProcessed := generateLuhnOrder(t, fmt.Sprintf("%d1", suffix))
	orderInvalid := generateLuhnOrder(t, fmt.Sprintf("%d2", suffix))
	orderWithdraw := generateLuhnOrder(t, fmt.Sprintf("%d3", suffix))

	var (
		accrualMu    sync.Mutex
		accrualCalls = make(map[string]int)
	)
	accrualSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		orderNum := strings.TrimPrefix(r.URL.Path, "/api/orders/")

		accrualMu.Lock()
		accrualCalls[orderNum]++
		attempt := accrualCalls[orderNum]
		accrualMu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		switch orderNum {
		case orderProcessed:
			w.WriteHeader(http.StatusOK)
			if attempt == 1 {
				_, _ = fmt.Fprintf(w, `{"order":%q,"status":"PROCESSING"}`, orderProcessed)
				return
			}
			_, _ = fmt.Fprintf(w, `{"order":%q,"status":"PROCESSED","accrual":500.5}`, orderProcessed)

		case orderInvalid:
			w.WriteHeader(http.StatusOK)

			_, _ = fmt.Fprintf(w, `{"order":%q,"status":"INVALID"}`, orderInvalid)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))

	log, err := logger.New("error", io.Discard)
	require.NoError(t, err)

	userRepo, err := postgres.NewUserRepository(pool)
	require.NoError(t, err)

	orderRepo, err := postgres.NewOrderRepository(pool)
	require.NoError(t, err)

	balanceRepo, err := postgres.NewBalanceRepository(pool)
	require.NoError(t, err)

	hasher := auth.NewBcryptHasher(bcrypt.MinCost)
	jwtManager, err := auth.NewJWTManager("e2e-test-secret", time.Hour)
	require.NoError(t, err)

	authSvc, err := service.NewAuthService(userRepo, hasher, jwtManager)
	require.NoError(t, err)

	orderSvc, err := service.NewOrderService(orderRepo)
	require.NoError(t, err)

	balanceSvc, err := service.NewBalanceService(balanceRepo)
	require.NoError(t, err)

	accrualClient, err := accrual.NewClient(accrualSrv.URL, 2*time.Second, log)
	require.NoError(t, err)

	accrualWorker, err := worker.NewAccrualWorker(orderRepo, accrualClient, log, worker.Config{
		PollInterval: 50 * time.Millisecond,
		BatchLimit:   20,
		Workers:      2,
	})
	require.NoError(t, err)

	router, err := httpapi.NewRouter(httpapi.RouterDeps{
		Logger:         log,
		AuthService:    authSvc,
		OrderService:   orderSvc,
		BalanceService: balanceSvc,
		TokenParser:    jwtManager,
		TokenTTL:       time.Hour,
		CookieSecure:   false,
	})
	require.NoError(t, err)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	appCtx, cancelApp := context.WithCancel(context.Background())
	application := app.New(config.Config{RunAddress: ln.Addr().String()}, log, router, accrualWorker)

	var (
		serveErr  error
		serveDone = make(chan struct{})
	)
	go func() {
		defer close(serveDone)
		serveErr = application.Serve(appCtx, ln)
	}()

	login := fmt.Sprintf("e2e_user_%d", suffix)
	t.Cleanup(func() {
		cancelApp()
		<-serveDone
		accrualSrv.Close()

		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE login = $1", login)

		pool.Close()
	})

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client := &http.Client{
		Timeout: 5 * time.Second,
		Jar:     jar,
	}

	baseURL := "http://" + ln.Addr().String()

	regBody := fmt.Sprintf(`{"login":%q,"password":"strong-password"}`, login)
	status, _ := doE2ERequest(t, client, http.MethodPost, baseURL+"/api/user/register", "application/json", []byte(regBody), false)
	require.Equal(t, http.StatusOK, status)

	status, _ = doE2ERequest(t, client, http.MethodPost, baseURL+"/api/user/orders", "text/plain", []byte(orderProcessed), true)
	require.Equal(t, http.StatusAccepted, status)

	status, _ = doE2ERequest(t, client, http.MethodPost, baseURL+"/api/user/orders", "text/plain", []byte(orderProcessed), false)
	require.Equal(t, http.StatusOK, status)

	status, _ = doE2ERequest(t, client, http.MethodPost, baseURL+"/api/user/orders", "text/plain", []byte(orderInvalid), false)
	require.Equal(t, http.StatusAccepted, status)

	var byNumber map[string]map[string]any
	deadline := time.Now().Add(5 * time.Second)

	for time.Now().Before(deadline) {
		status, body := doE2ERequest(t, client, http.MethodGet, baseURL+"/api/user/orders", "", nil, false)

		if status == http.StatusOK {
			var orders []map[string]any
			require.NoError(t, json.Unmarshal(body, &orders))

			tmp := make(map[string]map[string]any, len(orders))
			for _, o := range orders {
				if num, ok := o["number"].(string); ok {
					tmp[num] = o
				}
			}

			if tmp[orderProcessed]["status"] == "PROCESSED" && tmp[orderInvalid]["status"] == "INVALID" {
				byNumber = tmp
				break
			}
		}

		time.Sleep(50 * time.Millisecond)
	}

	require.Len(t, byNumber, 2)
	assert.Equal(t, "PROCESSED", byNumber[orderProcessed]["status"])

	assert.Equal(t, 500.5, byNumber[orderProcessed]["accrual"])

	assert.Equal(t, "INVALID", byNumber[orderInvalid]["status"])

	_, hasInvalidAccrual := byNumber[orderInvalid]["accrual"]
	assert.False(t, hasInvalidAccrual)

	status, body := doE2ERequest(t, client, http.MethodGet, baseURL+"/api/user/balance", "", nil, false)
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"current":500.5,"withdrawn":0}`, string(body))

	badWithdraw := fmt.Sprintf(`{"order":%q,"sum":600}`, orderWithdraw)
	status, _ = doE2ERequest(t, client, http.MethodPost, baseURL+"/api/user/balance/withdraw", "application/json", []byte(badWithdraw), false)
	require.Equal(t, http.StatusPaymentRequired, status)

	okWithdraw := fmt.Sprintf(`{"order":%q,"sum":100.25}`, orderWithdraw)
	status, _ = doE2ERequest(t, client, http.MethodPost, baseURL+"/api/user/balance/withdraw", "application/json", []byte(okWithdraw), false)
	require.Equal(t, http.StatusOK, status)

	status, body = doE2ERequest(t, client, http.MethodGet, baseURL+"/api/user/balance", "", nil, false)
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"current":400.25,"withdrawn":100.25}`, string(body))

	status, body = doE2ERequest(t, client, http.MethodGet, baseURL+"/api/user/withdrawals", "", nil, false)
	require.Equal(t, http.StatusOK, status)

	var withdrawals []map[string]any
	require.NoError(t, json.Unmarshal(body, &withdrawals))

	require.Len(t, withdrawals, 1)

	assert.Equal(t, orderWithdraw, withdrawals[0]["order"])

	assert.Equal(t, 100.25, withdrawals[0]["sum"])

	processedAtStr, _ := withdrawals[0]["processed_at"].(string)
	_, err = time.Parse(time.RFC3339, processedAtStr)
	require.NoError(t, err)

	cancelApp()
	select {
	case <-serveDone:
		require.NoError(t, serveErr)

	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for graceful shutdown")
	}
}

func generateLuhnOrder(t *testing.T, base string) string {
	t.Helper()

	sum := 0
	double := true
	for i := len(base) - 1; i >= 0; i-- {
		digit := int(base[i] - '0')
		if double {
			digit *= 2
			if digit > 9 {
				digit -= 9
			}
		}
		sum += digit
		double = !double
	}

	checkDigit := (10 - (sum % 10)) % 10
	number := fmt.Sprintf("%s%d", base, checkDigit)
	require.True(t, domain.IsValidLuhn(number))

	return number
}

func doE2ERequest(
	t *testing.T,
	client *http.Client,
	method string,
	url string,
	contentType string,
	body []byte,
	useGzip bool,
) (int, []byte) {
	t.Helper()

	var bodyReader io.Reader
	if body != nil {
		if useGzip {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			_, err := gz.Write(body)

			require.NoError(t, err)
			require.NoError(t, gz.Close())

			bodyReader = &buf
		} else {
			bodyReader = bytes.NewReader(body)
		}
	}

	req, err := http.NewRequest(method, url, bodyReader)
	require.NoError(t, err)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if useGzip {
		req.Header.Set("Content-Encoding", "gzip")
	}

	resp, err := client.Do(req)
	require.NoError(t, err)

	defer func() {
		require.NoError(t, resp.Body.Close())
	}()

	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, respBody
}
