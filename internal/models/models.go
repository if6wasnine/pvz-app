// Package models описывает ровно три таблицы предметной области.
package models

import "time"

const (
	RoleEmployee = "employee"
	RoleAdmin    = "admin"
	StatusInPVZ  = "in_pvz"
	StatusIssued = "issued"
)

// User — учётная запись. Хеш никогда не сериализуется в JSON.
type User struct {
	ID           int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Login        string `json:"login" gorm:"type:varchar(50);not null;uniqueIndex;check:users_login_nonempty,length(btrim(login)) > 0"`
	PasswordHash string `json:"-" gorm:"type:varchar(255);not null"`
	Role         string `json:"role" gorm:"type:varchar(20);not null;default:employee;check:users_role_valid,role IN ('employee','admin')"`
}

// Recipient — получатель; одинаковые ФИО и телефоны допустимы.
type Recipient struct {
	ID       int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	FullName string `json:"full_name" gorm:"type:varchar(150);not null;check:recipients_name_nonempty,length(btrim(full_name)) > 0"`
	Phone    string `json:"phone" gorm:"type:varchar(20);not null;check:recipients_phone_nonempty,length(btrim(phone)) > 0"`
}

// Order фиксирует поступление и выдачу; Recipient задаёт внешний ключ RESTRICT.
type Order struct {
	ID          int64      `json:"id" gorm:"primaryKey;autoIncrement"`
	OrderNumber string     `json:"order_number" gorm:"type:varchar(50);not null;uniqueIndex;check:orders_number_nonempty,length(btrim(order_number)) > 0"`
	RecipientID int64      `json:"recipient_id" gorm:"not null"`
	Recipient   Recipient  `json:"recipient" gorm:"constraint:OnUpdate:RESTRICT,OnDelete:RESTRICT"`
	Status      string     `json:"status" gorm:"type:varchar(20);not null;default:in_pvz;check:orders_state_valid,(status = 'in_pvz' AND issued_at IS NULL) OR (status = 'issued' AND issued_at IS NOT NULL AND issued_at >= received_at)"`
	ReceivedAt  time.Time  `json:"received_at" gorm:"type:timestamptz;not null"`
	IssuedAt    *time.Time `json:"issued_at" gorm:"type:timestamptz"`
}

// Statistics — агрегаты одного снимка БД, отдельной таблицы не создаёт.
type Statistics struct {
	TotalOrders int64 `json:"total_orders"`
	InPVZ       int64 `json:"in_pvz"`
	Issued      int64 `json:"issued"`
	TotalUsers  int64 `json:"total_users"`
}
