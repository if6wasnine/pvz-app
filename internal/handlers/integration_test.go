package handlers_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gorm.io/gorm"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"pvz-app/internal/database"
	"pvz-app/internal/handlers"
	"pvz-app/internal/middleware"
	"pvz-app/internal/models"
	"pvz-app/internal/repository"
	"pvz-app/internal/services"
	"strings"
	"sync"
	"testing"
	"time"
)

type client struct {
	t          *testing.T
	http       *http.Client
	base, csrf string
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, http: &http.Client{Jar: jar, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, base: base}
	result := c.call("GET", "/api/auth/session", nil, 200)
	c.csrf = result["csrf_token"].(string)
	return c
}
func (c *client) call(method, path string, body any, status int) map[string]any {
	c.t.Helper()
	result, got, err := c.request(method, path, body, c.csrf)
	if err != nil {
		c.t.Fatal(err)
	}
	if got != status {
		c.t.Fatalf("%s %s: got %d want %d, body=%v", method, path, got, status, result)
	}
	return result
}
func (c *client) request(method, path string, body any, csrf string) (map[string]any, int, error) {
	data, _ := json.Marshal(body)
	req, err := http.NewRequest(method, c.base+path, bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	response, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	var result map[string]any
	if strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") {
		if err = json.NewDecoder(response.Body).Decode(&result); err != nil {
			return nil, 0, err
		}
		raw, _ := json.Marshal(result)
		for _, secret := range []string{"password_hash", "$2a$", "$2b$", "postgres://", "SQLSTATE"} {
			if bytes.Contains(raw, []byte(secret)) {
				return nil, 0, fmt.Errorf("sensitive response field: %s", secret)
			}
		}
	}
	return result, response.StatusCode, nil
}
func (c *client) login(login, password string) {
	result := c.call("POST", "/api/auth/login", map[string]any{"login": login, "password": password}, 200)
	c.csrf = result["csrf_token"].(string)
}
func recordID(result map[string]any) int64 {
	return int64(result["data"].(map[string]any)["id"].(float64))
}
func records(result map[string]any) []any { return result["data"].([]any) }

// TestPostgresScenarios использует отдельную временную схему реального PostgreSQL.
// Без TEST_DATABASE_URL тест явно пропускается, обычная БД приложения не затрагивается.
func TestPostgresScenarios(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL не задан: требуется PostgreSQL")
	}
	control, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	rawControl, _ := control.DB()
	defer rawControl.Close()
	schema := fmt.Sprintf("pvz_test_%d", time.Now().UnixNano())
	if err = control.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal("cannot create isolated schema")
	}
	defer control.Exec("DROP SCHEMA " + schema + " CASCADE")
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("TEST_DATABASE_URL must be URL")
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	db, err := database.Open(parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	if err = database.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err = database.Seed(db); err != nil {
		t.Fatal(err)
	}
	service := &services.Service{Repo: &repository.Repository{DB: db}}
	server := httptest.NewServer(handlers.Router(service, middleware.NewSessions(false)))
	defer server.Close()
	admin := newClient(t, server.URL)
	admin.login("admin", "Admin-PVZ-2026")
	employee := newClient(t, server.URL)
	employee.login("employee", "Employee-PVZ-2026")
	guest := newClient(t, server.URL)
	var recipientID, orderID, registeredID int64
	run := func(name string, check func(*testing.T)) {
		t.Run(name, func(current *testing.T) {
			admin.t = current
			employee.t = current
			guest.t = current
			check(current)
		})
	}
	run("01_registration_login_logout", func(t *testing.T) {
		guest.call("POST", "/api/auth/login", map[string]any{"login": "employee", "password": "wrong"}, 401)
		guest.call("POST", "/api/auth/login", map[string]any{"login": "missing", "password": "wrong"}, 401)
		registration := guest.call("POST", "/api/auth/register", map[string]any{"login": "registered", "password": "пароль"}, 201)
		u := registration["user"].(map[string]any)
		if u["role"] != "employee" {
			t.Fatal("registration must assign employee")
		}
		registeredID = int64(u["id"].(float64))
		guest.call("POST", "/api/auth/register", map[string]any{"login": "registered", "password": "пароль"}, 409)
		guest.login("registered", "пароль")
		state := guest.call("GET", "/api/auth/session", nil, 200)
		if state["authenticated"] != true {
			t.Fatal("not authenticated")
		}
		oldCookies := guest.http.Jar.Cookies(mustURL(server.URL))
		oldToken := guest.csrf
		guest.call("POST", "/api/auth/logout", nil, 200)
		guest.call("GET", "/api/orders", nil, 401)
		replay := newClient(t, server.URL)
		replay.http.Jar.SetCookies(mustURL(server.URL), oldCookies)
		replay.csrf = oldToken
		replay.call("GET", "/api/orders", nil, 401)
	})
	run("02_access_control", func(t *testing.T) {
		for _, path := range []string{"/api/orders", "/api/recipients", "/api/statistics", "/api/users"} {
			guest.call("GET", path, nil, 401)
		}
		for _, page := range []string{"/orders", "/recipients", "/statistics", "/users", "/about"} {
			guest.call("GET", page, nil, 303)
		}
		employee.call("GET", "/users", nil, 403)
		employee.call("GET", "/api/users", nil, 403)
		employee.call("DELETE", "/api/orders/1", nil, 403)
		employee.call("DELETE", "/api/recipients/1", nil, 403)
		employee.call("PATCH", "/api/users/1/role", map[string]any{"role": "employee"}, 403)
	})
	run("03_recipients", func(t *testing.T) {
		input := map[string]any{"full_name": "Тестовый Получатель", "phone": "+7 999 123-45-67"}
		result := employee.call("POST", "/api/recipients", input, 201)
		recipientID = recordID(result)
		duplicate := employee.call("POST", "/api/recipients", input, 201)
		admin.call("DELETE", fmt.Sprintf("/api/recipients/%d", recordID(duplicate)), nil, 200)
		employee.call("PUT", fmt.Sprintf("/api/recipients/%d", recipientID), map[string]any{"full_name": "Тестовый Получатель Обновлён", "phone": "+7 999 765-43-21"}, 200)
		list := records(employee.call("GET", "/api/recipients?q="+url.QueryEscape("765-43")+"&sort=full_name&direction=desc", nil, 200))
		if len(list) != 1 {
			t.Fatal("phone search")
		}
	})
	run("04_orders_and_duplicates", func(t *testing.T) {
		input := map[string]any{"order_number": "TEST-001", "recipient_id": recipientID}
		result := employee.call("POST", "/api/orders", input, 201)
		orderID = recordID(result)
		data := result["data"].(map[string]any)
		if data["recipient"].(map[string]any)["id"] != float64(recipientID) {
			t.Fatal("arrival must contain recipient")
		}
		if data["status"] != "in_pvz" || data["issued_at"] != nil || data["received_at"] == nil {
			t.Fatal("arrival state")
		}
		employee.call("POST", "/api/orders", input, 409)
		employee.call("PUT", fmt.Sprintf("/api/orders/%d", orderID), map[string]any{"order_number": "TEST-002", "recipient_id": recipientID}, 200)
		employee.call("PUT", fmt.Sprintf("/api/orders/%d", orderID), map[string]any{"order_number": "PVZ-1001", "recipient_id": recipientID}, 409)
	})
	run("05_concurrent_and_repeated_issue", func(t *testing.T) {
		var wg sync.WaitGroup
		statuses := make(chan int, 8)
		failures := make(chan error, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, status, err := employee.request("POST", fmt.Sprintf("/api/orders/%d/issue", orderID), nil, employee.csrf)
				if err != nil {
					failures <- err
				}
				statuses <- status
			}()
		}
		wg.Wait()
		close(statuses)
		close(failures)
		for err := range failures {
			t.Fatal(err)
		}
		successes, conflicts := 0, 0
		for status := range statuses {
			if status == 200 {
				successes++
			} else if status == 409 {
				conflicts++
			} else {
				t.Fatalf("unexpected issue status %d", status)
			}
		}
		if successes != 1 || conflicts != 7 {
			t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
		}
		employee.call("POST", fmt.Sprintf("/api/orders/%d/issue", orderID), nil, 409)
		var before models.Order
		db.First(&before, orderID)
		employee.call("PUT", fmt.Sprintf("/api/orders/%d", orderID), map[string]any{"order_number": "TEST-ISSUED", "recipient_id": recipientID}, 200)
		var after models.Order
		db.First(&after, orderID)
		if after.Status != "issued" || after.IssuedAt == nil || after.IssuedAt.Before(after.ReceivedAt) || !after.ReceivedAt.Equal(before.ReceivedAt) || !after.IssuedAt.Equal(*before.IssuedAt) {
			t.Fatal("invalid issue or editable timestamps")
		}
	})
	run("06_combined_search_filter_sort", func(t *testing.T) {
		employee.call("POST", "/api/orders", map[string]any{"order_number": "TEST-A", "recipient_id": recipientID}, 201)
		employee.call("POST", "/api/orders", map[string]any{"order_number": "TEST-Z", "recipient_id": recipientID}, 201)
		list := records(employee.call("GET", "/api/orders?q="+url.QueryEscape("Тестовый")+"&status=in_pvz&sort=order_number&direction=desc", nil, 200))
		if len(list) != 2 || list[0].(map[string]any)["order_number"] != "TEST-Z" || list[1].(map[string]any)["order_number"] != "TEST-A" {
			t.Fatal("combined criteria or sorting")
		}
		for _, sort := range []string{"status", "received_at", "order_number"} {
			employee.call("GET", "/api/orders?sort="+sort+"&direction=asc", nil, 200)
		}
		if len(records(employee.call("GET", "/api/orders?q=NO-SUCH-ORDER", nil, 200))) != 0 {
			t.Fatal("empty search")
		}
		if len(records(employee.call("GET", "/api/orders?q=%27%20OR%201%3D1%20--", nil, 200))) != 0 {
			t.Fatal("SQL injection")
		}
		if len(records(employee.call("GET", "/api/orders?q=%25", nil, 200))) != 0 {
			t.Fatal("literal wildcard search")
		}
	})
	run("07_delete_and_foreign_key", func(t *testing.T) {
		admin.call("DELETE", fmt.Sprintf("/api/recipients/%d", recipientID), nil, 409)
		admin.call("DELETE", fmt.Sprintf("/api/orders/%d", orderID), nil, 200)
		admin.call("DELETE", fmt.Sprintf("/api/orders/%d", orderID), nil, 404)
		items := records(admin.call("GET", "/api/orders?q=TEST-", nil, 200))
		for _, item := range items {
			key := int64(item.(map[string]any)["id"].(float64))
			admin.call("DELETE", fmt.Sprintf("/api/orders/%d", key), nil, 200)
		}
		admin.call("DELETE", fmt.Sprintf("/api/recipients/%d", recipientID), nil, 200)
	})
	run("08_live_role_changes", func(t *testing.T) {
		registered := newClient(t, server.URL)
		registered.login("registered", "пароль")
		registered.call("GET", "/api/users", nil, 403)
		admin.call("PATCH", fmt.Sprintf("/api/users/%d/role", registeredID), map[string]any{"role": "admin"}, 200)
		registered.call("GET", "/api/users", nil, 200)
		admin.call("PATCH", fmt.Sprintf("/api/users/%d/role", registeredID), map[string]any{"role": "employee"}, 200)
		registered.call("GET", "/api/users", nil, 403)
	})
	run("09_statistics_match_database", func(t *testing.T) {
		result := employee.call("GET", "/api/statistics", nil, 200)["data"].(map[string]any)
		checks := []struct {
			model any
			where string
			key   string
		}{{&models.Order{}, "", "total_orders"}, {&models.Order{}, "status = 'in_pvz'", "in_pvz"}, {&models.Order{}, "status = 'issued'", "issued"}, {&models.User{}, "", "total_users"}}
		for _, check := range checks {
			var count int64
			query := db.Model(check.model)
			if check.where != "" {
				query = query.Where(check.where)
			}
			if err := query.Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if result[check.key] != float64(count) {
				t.Fatal("wrong aggregate: " + check.key)
			}
		}
	})
	run("10_validation_missing_records_and_constraints", func(t *testing.T) {
		for _, input := range []any{map[string]any{}, map[string]any{"full_name": " ", "phone": "1"}, map[string]any{"full_name": "А", "phone": strings.Repeat("1", 21)}} {
			employee.call("POST", "/api/recipients", input, 400)
		}
		employee.call("POST", "/api/orders", map[string]any{"order_number": "A", "recipient_id": 0}, 400)
		employee.call("POST", "/api/orders", map[string]any{"order_number": "A", "recipient_id": 1, "status": "issued"}, 400)
		guest.call("POST", "/api/auth/register", map[string]any{"login": "x", "password": "p", "role": "admin"}, 403) // устаревший CSRF после выхода
		fresh := newClient(t, server.URL)
		fresh.call("POST", "/api/auth/register", map[string]any{"login": "x", "password": "p", "role": "admin"}, 400)
		fresh.call("POST", "/api/auth/register", map[string]any{"login": strings.Repeat("x", 51), "password": "p"}, 400)
		fresh.call("POST", "/api/auth/register", map[string]any{"login": "x", "password": strings.Repeat("я", 37)}, 400)
		for _, suffix := range []string{"sort=number;DROP%20TABLE%20orders", "sort=number%3BDROP%20TABLE%20orders", "sort=status&sort=received_at", "direction=sideways", "status=lost"} {
			employee.call("GET", "/api/orders?"+suffix, nil, 400)
		}
		employee.call("GET", "/api/recipients?sort=phone", nil, 400)
		employee.call("PUT", "/api/recipients/999999999", map[string]any{"full_name": "A", "phone": "1"}, 404)
		employee.call("PUT", "/api/orders/999999999", map[string]any{"order_number": "A", "recipient_id": 1}, 404)
		employee.call("POST", "/api/orders/999999999/issue", nil, 404)
		employee.call("POST", "/api/orders/no-id/issue", nil, 400)
		employee.call("POST", "/api/orders", map[string]any{"order_number": "A", "recipient_id": 999999999}, 409)
		admin.call("DELETE", "/api/recipients/999999999", nil, 404)
		admin.call("PATCH", fmt.Sprintf("/api/users/%d/role", registeredID), map[string]any{"role": "root"}, 400)
		admin.call("PATCH", "/api/users/999999999/role", map[string]any{"role": "employee"}, 404)
		employee.call("GET", "/api/missing", nil, 404)
		employee.call("GET", "/missing", nil, 404)
		// Проверка CHECK, FK и обязательных полей непосредственно на PostgreSQL.
		for _, statement := range []string{
			"INSERT INTO orders(order_number, recipient_id, status, received_at) VALUES ('BAD-1', 1, 'issued', NOW())",
			"INSERT INTO orders(order_number, recipient_id, status, received_at, issued_at) VALUES ('BAD-2', 1, 'in_pvz', NOW(), NOW())",
			"INSERT INTO orders(order_number, recipient_id, status, received_at, issued_at) VALUES ('BAD-3', 1, 'issued', NOW(), NOW() - INTERVAL '1 hour')",
			"INSERT INTO users(login,password_hash,role) VALUES ('bad-role','hash','root')",
			"INSERT INTO recipients(full_name) VALUES ('no-phone')",
		} {
			if err := db.Transaction(func(tx *gorm.DB) error { return tx.Exec(statement).Error }); err == nil {
				t.Fatalf("constraint accepted: %s", statement)
			}
		}
	})
	run("11_restart_preserves_data_and_invalidates_sessions", func(t *testing.T) {
		keeper := employee.call("POST", "/api/recipients", map[string]any{"full_name": "Перезапуск", "phone": "123"}, 201)
		key := recordID(keeper)
		// Удалённая демонстрационная запись также не должна появиться снова.
		admin.call("DELETE", "/api/orders/1", nil, 200)
		var before int64
		db.Model(&models.Order{}).Count(&before)
		if err := database.Migrate(db); err != nil {
			t.Fatal(err)
		}
		if err := database.Seed(db); err != nil {
			t.Fatal(err)
		}
		replacement := httptest.NewServer(handlers.Router(service, middleware.NewSessions(false)))
		defer replacement.Close()
		restarted := newClient(t, replacement.URL)
		restarted.http.Jar.SetCookies(mustURL(replacement.URL), employee.http.Jar.Cookies(mustURL(server.URL)))
		restarted.csrf = employee.csrf
		restarted.call("GET", "/api/orders", nil, 401)
		var persisted models.Recipient
		if err := db.First(&persisted, key).Error; err != nil || persisted.FullName != "Перезапуск" {
			t.Fatal("data lost")
		}
		var after int64
		db.Model(&models.Order{}).Count(&after)
		if before != after {
			t.Fatal("seed recreated deleted data")
		}
		admin.call("DELETE", fmt.Sprintf("/api/recipients/%d", key), nil, 200)
	})
	run("12_csrf_and_cookie", func(t *testing.T) {
		for _, token := range []string{"", "wrong"} {
			_, status, err := employee.request("POST", "/api/recipients", map[string]any{"full_name": "X", "phone": "1"}, token)
			if err != nil || status != 403 {
				t.Fatalf("CSRF got %d %v", status, err)
			}
		}
		fresh := newClient(t, server.URL)
		for _, path := range []string{"/api/auth/register", "/api/auth/login", "/api/auth/logout"} {
			_, status, err := fresh.request("POST", path, map[string]any{"login": "x", "password": "p"}, "")
			if err != nil || status != 403 {
				t.Fatal("auth CSRF")
			}
		}
		response, err := http.Get(server.URL + "/api/auth/session")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		cookies := response.Cookies()
		if len(cookies) == 0 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
			t.Fatal("unsafe session cookie")
		}
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("session caching")
		}
	})
	run("13_exact_schema_and_defaults", func(t *testing.T) {
		type column struct {
			TableName              string
			ColumnName             string
			DataType               string
			IsNullable             string
			CharacterMaximumLength *int64
			ColumnDefault          *string
		}
		var columns []column
		if err := db.Raw("SELECT table_name,column_name,data_type,is_nullable,character_maximum_length,column_default FROM information_schema.columns WHERE table_schema = ? ORDER BY table_name,ordinal_position", schema).Scan(&columns).Error; err != nil {
			t.Fatal(err)
		}
		expected := map[string]map[string]string{
			"users":      {"id": "bigint", "login": "character varying:50", "password_hash": "character varying:255", "role": "character varying:20"},
			"recipients": {"id": "bigint", "full_name": "character varying:150", "phone": "character varying:20"},
			"orders":     {"id": "bigint", "order_number": "character varying:50", "recipient_id": "bigint", "status": "character varying:20", "received_at": "timestamp with time zone", "issued_at": "timestamp with time zone"},
		}
		if len(columns) != 13 {
			t.Fatalf("got %d columns instead of 13", len(columns))
		}
		for _, column := range columns {
			kind := column.DataType
			if column.CharacterMaximumLength != nil {
				kind += fmt.Sprintf(":%d", *column.CharacterMaximumLength)
			}
			if expected[column.TableName][column.ColumnName] != kind {
				t.Fatalf("unexpected column: %+v", column)
			}
			nullable := "NO"
			if column.TableName == "orders" && column.ColumnName == "issued_at" {
				nullable = "YES"
			}
			if column.IsNullable != nullable {
				t.Fatal("incorrect nullability", column)
			}
			if column.ColumnName == "id" && (column.ColumnDefault == nil || !strings.Contains(*column.ColumnDefault, "nextval(")) {
				t.Fatal("id not generated automatically")
			}
		}
		var tables int64
		if err := db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = ? AND table_type='BASE TABLE'", schema).Scan(&tables).Error; err != nil || tables != 3 {
			t.Fatal("expected exactly three tables", err, tables)
		}
		tx := db.Begin()
		if tx.Error != nil {
			t.Fatal(tx.Error)
		}
		defer tx.Rollback()
		var defaultUser models.User
		if err := tx.Raw("INSERT INTO users(login,password_hash) VALUES (?,?) RETURNING *", "default-check", "hash").Scan(&defaultUser).Error; err != nil {
			t.Fatal(err)
		}
		if defaultUser.ID <= 0 || defaultUser.Role != "employee" {
			t.Fatal("wrong user defaults")
		}
		var defaultOrder models.Order
		if err := tx.Raw("INSERT INTO orders(order_number,recipient_id,received_at) VALUES (?,?,CURRENT_TIMESTAMP) RETURNING *", "DEFAULT-CHECK", 1).Scan(&defaultOrder).Error; err != nil {
			t.Fatal(err)
		}
		if defaultOrder.ID <= 0 || defaultOrder.Status != "in_pvz" || defaultOrder.IssuedAt != nil {
			t.Fatal("wrong order defaults")
		}
	})
	run("14_csrf_all_mutations", func(t *testing.T) {
		before := admin.call("GET", "/api/statistics", nil, 200)
		for _, route := range []struct{ method, path string }{
			{"POST", "/api/auth/register"}, {"POST", "/api/auth/login"}, {"POST", "/api/auth/logout"},
			{"POST", "/api/orders"}, {"PUT", "/api/orders/999999999"}, {"POST", "/api/orders/999999999/issue"}, {"DELETE", "/api/orders/999999999"},
			{"POST", "/api/recipients"}, {"PUT", "/api/recipients/999999999"}, {"DELETE", "/api/recipients/999999999"}, {"PATCH", "/api/users/1/role"},
		} {
			for _, token := range []string{"", "wrong-token"} {
				_, status, err := admin.request(route.method, route.path, map[string]any{}, token)
				if err != nil || status != 403 {
					t.Fatalf("CSRF %s %s: %d %v", route.method, route.path, status, err)
				}
			}
		}
		after := admin.call("GET", "/api/statistics", nil, 200)
		a, _ := json.Marshal(before)
		b, _ := json.Marshal(after)
		if !bytes.Equal(a, b) {
			t.Fatal("CSRF request changed data")
		}
	})
	run("15_malformed_json_and_content_type", func(t *testing.T) {
		for _, input := range []struct{ body, contentType string }{
			{"{", "application/json"}, {"[]", "application/json"}, {"null", "application/json"}, {"{} {}", "application/json"},
			{`{"order_number":"X","recipient_id":"1"}`, "application/json"},
			{`{"order_number":"X","recipient_id":1,"issued_at":"2026-01-01"}`, "application/json"},
			{strings.Repeat(" ", 17*1024) + "{}", "application/json"}, {"{}", "text/plain"},
		} {
			req, err := http.NewRequest("POST", server.URL+"/api/orders", strings.NewReader(input.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", input.contentType)
			req.Header.Set("X-CSRF-Token", employee.csrf)
			response, err := employee.http.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 400 {
				t.Fatalf("invalid JSON accepted: status=%d", response.StatusCode)
			}
		}
	})
	run("16_change_recipient_preserves_state_and_sorting", func(t *testing.T) {
		first := recordID(employee.call("POST", "/api/recipients", map[string]any{"full_name": "REVIEW A", "phone": "1"}, 201))
		second := recordID(employee.call("POST", "/api/recipients", map[string]any{"full_name": "REVIEW Z", "phone": "2"}, 201))
		created := employee.call("POST", "/api/orders", map[string]any{"order_number": "REVIEW-ONE", "recipient_id": first}, 201)
		key := recordID(created)
		before := created["data"].(map[string]any)
		updated := employee.call("PUT", fmt.Sprintf("/api/orders/%d", key), map[string]any{"order_number": "REVIEW-TWO", "recipient_id": second}, 200)["data"].(map[string]any)
		if updated["recipient_id"] != float64(second) || updated["recipient"].(map[string]any)["full_name"] != "REVIEW Z" || updated["status"] != "in_pvz" || updated["received_at"] != before["received_at"] || updated["issued_at"] != nil {
			t.Fatal("incorrect recipient update", updated)
		}
		var persisted models.Order
		if err := db.First(&persisted, key).Error; err != nil || persisted.RecipientID != second {
			t.Fatal("recipient was not persisted", err)
		}
		for _, direction := range []string{"asc", "desc"} {
			list := records(employee.call("GET", "/api/recipients?q=REVIEW&sort=full_name&direction="+direction, nil, 200))
			want := "REVIEW A"
			if direction == "desc" {
				want = "REVIEW Z"
			}
			if len(list) != 2 || list[0].(map[string]any)["full_name"] != want {
				t.Fatal("incorrect recipient sorting")
			}
		}
		admin.call("DELETE", fmt.Sprintf("/api/orders/%d", key), nil, 200)
		admin.call("DELETE", fmt.Sprintf("/api/recipients/%d", first), nil, 200)
		admin.call("DELETE", fmt.Sprintf("/api/recipients/%d", second), nil, 200)
	})
	run("17_session_rotation_and_password_boundaries", func(t *testing.T) {
		fresh := newClient(t, server.URL)
		oldToken := fresh.csrf
		oldCookies := fresh.http.Jar.Cookies(mustURL(server.URL))
		fresh.login("employee", "Employee-PVZ-2026")
		newCookies := fresh.http.Jar.Cookies(mustURL(server.URL))
		if oldToken == fresh.csrf || oldCookies[0].Value == newCookies[0].Value {
			t.Fatal("session did not rotate")
		}
		replay := newClient(t, server.URL)
		replay.http.Jar.SetCookies(mustURL(server.URL), oldCookies)
		replay.call("GET", "/api/orders", nil, 401)
		_, status, err := fresh.request("POST", "/api/recipients", map[string]any{"full_name": "X", "phone": "1"}, admin.csrf)
		if err != nil || status != 403 {
			t.Fatal("CSRF from another session was accepted")
		}
		for i, symbol := range []string{"a", "я"} {
			login := fmt.Sprintf("boundary-%d", i)
			fresh.call("POST", "/api/auth/register", map[string]any{"login": login, "password": strings.Repeat(symbol, 36)}, 201)
			fresh.call("POST", "/api/auth/register", map[string]any{"login": login + "-long", "password": strings.Repeat(symbol, 37)}, 400)
		}
	})
	run("18_database_failure_is_safe_500", func(t *testing.T) {
		closedDB, err := database.Open(parsed.String())
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := closedDB.DB()
		raw.Close()
		broken := httptest.NewServer(handlers.Router(&services.Service{Repo: &repository.Repository{DB: closedDB}}, middleware.NewSessions(false)))
		defer broken.Close()
		caller := newClient(t, broken.URL)
		response := caller.call("POST", "/api/auth/login", map[string]any{"login": "employee", "password": "Employee-PVZ-2026"}, 500)
		if response["error"] != "Не удалось выполнить операцию. Попробуйте позже." {
			t.Fatal("unexpected internal error", response)
		}
		caller.call("GET", "/api/auth/session", nil, 200)
	})

}
func mustURL(value string) *url.URL { parsed, _ := url.Parse(value); return parsed }
