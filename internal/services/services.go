// Package services проверяет данные и реализует правила предметной области.
package services

import (
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"pvz-app/internal/models"
	"pvz-app/internal/repository"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Error содержит только безопасное сообщение и HTTP-статус.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string     { return e.Message }
func Invalid(message string) error { return &Error{400, message} }

// DBError не передаёт пользователю внутренние сообщения PostgreSQL.
func DBError(err error, duplicate string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &Error{404, "Запись не найдена."}
	}
	if errors.Is(err, repository.ErrAlreadyIssued) {
		return &Error{409, "Заказ уже выдан. Повторная выдача невозможна."}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			return &Error{409, duplicate}
		case "23503":
			return &Error{409, "Операция невозможна: запись связана с другими данными. Проверьте получателя и связанные заказы."}
		case "23514", "23502", "22001":
			return Invalid("Данные нарушают ограничения. Проверьте обязательные поля, длину и значения.")
		}
	}
	return &Error{500, "Не удалось выполнить операцию. Попробуйте позже."}
}

// Service отделяет HTTP-слой от операций с БД.
type Service struct{ Repo *repository.Repository }

type Credentials struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}
type RecipientInput struct {
	FullName string `json:"full_name"`
	Phone    string `json:"phone"`
}
type OrderInput struct {
	OrderNumber string `json:"order_number"`
	RecipientID int64  `json:"recipient_id"`
}
type RoleInput struct {
	Role string `json:"role"`
}

func text(value, label string, max int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || !utf8.ValidString(value) || strings.ContainsRune(value, 0) || utf8.RuneCountInString(value) > max {
		return "", Invalid(label + ": заполните поле (не более " + strconv.Itoa(max) + " символов).")
	}
	return value, nil
}
func credentials(input Credentials) (Credentials, error) {
	var err error
	input.Login, err = text(input.Login, "Логин", 50)
	if err != nil {
		return input, err
	}
	if strings.TrimSpace(input.Password) == "" || !utf8.ValidString(input.Password) || strings.ContainsRune(input.Password, 0) {
		return input, Invalid("Введите непустой пароль из допустимых символов.")
	}
	if utf8.RuneCountInString(input.Password) > 36 {
		return input, Invalid("Длина пароля не должна превышать 36 символов.")
	}
	if len(input.Password) > 72 {
		return input, Invalid("Пароль слишком длинный. Сократите количество символов.")
	}
	return input, nil
}
func (s *Service) Register(input Credentials) (models.User, error) {
	input, err := credentials(input)
	if err != nil {
		return models.User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return models.User{}, DBError(err, "")
	}
	user := models.User{Login: input.Login, PasswordHash: string(hash), Role: models.RoleEmployee}
	err = s.Repo.CreateUser(&user)
	return user, DBError(err, "Этот логин уже занят.")
}
func (s *Service) Login(input Credentials) (models.User, error) {
	input, err := credentials(input)
	if err != nil {
		return models.User{}, err
	}
	user, err := s.Repo.UserByLogin(input.Login)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return models.User{}, DBError(err, "")
	}
	// При неизвестном логине также выполняется BCrypt, без раскрытия наличия учётной записи.
	hash := user.PasswordHash
	if err != nil {
		hash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password)) != nil || err != nil {
		return models.User{}, &Error{401, "Неверный логин или пароль."}
	}
	return user, nil
}

// ListOptions принимает сортировку только из фиксированного перечня.
func ListOptions(q, status, sort, direction string, orders bool) (string, string, string, string, error) {
	q = strings.TrimSpace(q)
	if !utf8.ValidString(q) || utf8.RuneCountInString(q) > 200 || strings.ContainsRune(q, 0) {
		return "", "", "", "", Invalid("Поисковый запрос слишком длинный или некорректный.")
	}
	if direction == "" {
		direction = "asc"
	}
	if direction != "asc" && direction != "desc" {
		return "", "", "", "", Invalid("Направление сортировки: asc или desc.")
	}
	if orders {
		if sort == "" {
			sort = "received_at"
		}
		if sort != "order_number" && sort != "received_at" && sort != "status" {
			return "", "", "", "", Invalid("Недопустимое поле сортировки заказов.")
		}
		if status != "" && status != models.StatusInPVZ && status != models.StatusIssued {
			return "", "", "", "", Invalid("Недопустимый статус заказа.")
		}
	} else {
		if sort == "" {
			sort = "full_name"
		}
		if sort != "full_name" || status != "" {
			return "", "", "", "", Invalid("Для получателей доступна сортировка по ФИО.")
		}
	}
	return q, status, sort, direction, nil
}
func (s *Service) Orders(q, status, sort, direction string) ([]models.Order, error) {
	q, status, sort, direction, err := ListOptions(q, status, sort, direction, true)
	if err != nil {
		return nil, err
	}
	items, err := s.Repo.Orders(q, status, sort, direction)
	return items, DBError(err, "")
}
func orderInput(input OrderInput) (OrderInput, error) {
	var err error
	input.OrderNumber, err = text(input.OrderNumber, "Номер заказа", 50)
	if err != nil {
		return input, err
	}
	if input.RecipientID <= 0 {
		return input, Invalid("Выберите получателя.")
	}
	return input, nil
}
func (s *Service) CreateOrder(input OrderInput) (models.Order, error) {
	input, err := orderInput(input)
	if err != nil {
		return models.Order{}, err
	}
	order := models.Order{OrderNumber: input.OrderNumber, RecipientID: input.RecipientID, Status: models.StatusInPVZ, ReceivedAt: time.Now().UTC()}
	err = s.Repo.CreateOrder(&order)
	return order, DBError(err, "Заказ с таким номером уже существует.")
}
func (s *Service) UpdateOrder(id int64, input OrderInput) (models.Order, error) {
	input, err := orderInput(input)
	if err != nil {
		return models.Order{}, err
	}
	item, err := s.Repo.UpdateOrder(id, input.OrderNumber, input.RecipientID)
	return item, DBError(err, "Заказ с таким номером уже существует.")
}
func (s *Service) Issue(id int64) (models.Order, error) {
	item, err := s.Repo.Issue(id)
	return item, DBError(err, "")
}
func (s *Service) DeleteOrder(id int64) error { return DBError(s.Repo.DeleteOrder(id), "") }
func (s *Service) Recipients(q, sort, direction string) ([]models.Recipient, error) {
	q, _, _, direction, err := ListOptions(q, "", sort, direction, false)
	if err != nil {
		return nil, err
	}
	items, err := s.Repo.Recipients(q, direction)
	return items, DBError(err, "")
}
func recipientInput(input RecipientInput) (RecipientInput, error) {
	var err error
	input.FullName, err = text(input.FullName, "ФИО", 150)
	if err != nil {
		return input, err
	}
	input.Phone, err = text(input.Phone, "Телефон", 20)
	return input, err
}
func (s *Service) CreateRecipient(input RecipientInput) (models.Recipient, error) {
	input, err := recipientInput(input)
	if err != nil {
		return models.Recipient{}, err
	}
	item := models.Recipient{FullName: input.FullName, Phone: input.Phone}
	err = s.Repo.CreateRecipient(&item)
	return item, DBError(err, "")
}
func (s *Service) UpdateRecipient(id int64, input RecipientInput) (models.Recipient, error) {
	input, err := recipientInput(input)
	if err != nil {
		return models.Recipient{}, err
	}
	item, err := s.Repo.UpdateRecipient(id, input.FullName, input.Phone)
	return item, DBError(err, "")
}
func (s *Service) DeleteRecipient(id int64) error { return DBError(s.Repo.DeleteRecipient(id), "") }
func (s *Service) ChangeRole(id int64, role string) (models.User, error) {
	if role != models.RoleEmployee && role != models.RoleAdmin {
		return models.User{}, Invalid("Роль должна быть employee или admin.")
	}
	user, err := s.Repo.ChangeRole(id, role)
	return user, DBError(err, "")
}
func (s *Service) Users() ([]models.User, error) {
	users, err := s.Repo.Users()
	return users, DBError(err, "")
}
func (s *Service) Statistics() (models.Statistics, error) {
	stats, err := s.Repo.Statistics()
	return stats, DBError(err, "")
}
