package services

import (
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"strings"
	"testing"
)

func TestListAllowlist(t *testing.T) {
	for _, input := range []struct{ q, status, sort, direction string }{
		{"", "", "received_at; DROP TABLE orders", "asc"}, {"", "", "order_number", "up"}, {"", "unknown", "status", "desc"}, {strings.Repeat("я", 201), "", "status", "asc"},
	} {
		if _, _, _, _, err := ListOptions(input.q, input.status, input.sort, input.direction, true); err == nil {
			t.Fatalf("accepted invalid options: %+v", input)
		}
	}
	if _, _, _, _, err := ListOptions("Иванов", "in_pvz", "order_number", "desc", true); err != nil {
		t.Fatal(err)
	}
}
func TestRequiredFieldsAndBoundaries(t *testing.T) {
	for _, input := range []RecipientInput{{" ", "1"}, {"Имя", ""}, {"Имя", strings.Repeat("1", 21)}, {strings.Repeat("я", 151), "1"}} {
		if _, err := recipientInput(input); err == nil {
			t.Fatal("invalid recipient accepted")
		}
	}
	if _, err := recipientInput(RecipientInput{strings.Repeat("я", 150), strings.Repeat("1", 20)}); err != nil {
		t.Fatal("unicode length boundary", err)
	}
	if _, err := orderInput(OrderInput{"ABC", 0}); err == nil {
		t.Fatal("zero recipient")
	}
	for _, symbol := range []string{"a", "я"} {
		if _, err := credentials(Credentials{"login", strings.Repeat(symbol, 36)}); err != nil {
			t.Fatal("36 characters must be accepted", err)
		}
		if _, err := credentials(Credentials{"login", strings.Repeat(symbol, 37)}); err == nil {
			t.Fatal("37 characters must be rejected")
		}
	}
}
func TestSafeDatabaseErrors(t *testing.T) {
	for _, test := range []struct {
		err    error
		status int
	}{{gorm.ErrRecordNotFound, 404}, {&pgconn.PgError{Code: "23505", Message: "secret"}, 409}, {&pgconn.PgError{Code: "23503", Message: "secret"}, 409}, {errors.New("postgres://secret"), 500}} {
		err := DBError(test.err, "Повторяющееся значение.")
		var app *Error
		if !errors.As(err, &app) || app.Status != test.status || strings.Contains(app.Message, "secret") {
			t.Fatal("unsafe mapping", err)
		}
	}
}
