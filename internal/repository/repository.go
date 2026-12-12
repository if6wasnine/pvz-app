// Package repository содержит параметризованные операции GORM.
package repository

import (
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"pvz-app/internal/models"
	"strings"
	"time"
)

var ErrAlreadyIssued = errors.New("order already issued")

// Repository объединяет доступ к трём таблицам.
type Repository struct{ DB *gorm.DB }

func (r *Repository) UserByID(id int64) (models.User, error) {
	var u models.User
	err := r.DB.First(&u, id).Error
	return u, err
}
func (r *Repository) UserByLogin(login string) (models.User, error) {
	var u models.User
	err := r.DB.Where("login = ?", login).First(&u).Error
	return u, err
}
func (r *Repository) CreateUser(u *models.User) error { return r.DB.Create(u).Error }
func (r *Repository) Users() ([]models.User, error) {
	users := []models.User{}
	err := r.DB.Order("id ASC").Find(&users).Error
	return users, err
}

// ChangeRole обновляет только роль, не создавая отсутствующую запись.
func (r *Repository) ChangeRole(id int64, role string) (models.User, error) {
	var user models.User
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, id).Error; err != nil {
			return err
		}
		if err := tx.Model(&user).Update("role", role).Error; err != nil {
			return err
		}
		user.Role = role
		return nil
	})
	return user, err
}

// literalPattern трактует %, _ и обратную косую черту как обычные символы поиска.
func literalPattern(q string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
}

// Orders получает проверенное сервисом поле сортировки; пользовательский текст — только параметры.
func (r *Repository) Orders(q, status, sort, direction string) ([]models.Order, error) {
	orders := []models.Order{}
	query := r.DB.Model(&models.Order{}).Joins("JOIN recipients ON recipients.id = orders.recipient_id").Preload("Recipient")
	if q != "" {
		pattern := literalPattern(q)
		query = query.Where("(orders.order_number ILIKE ? OR recipients.full_name ILIKE ?)", pattern, pattern)
	}
	if status != "" {
		query = query.Where("orders.status = ?", status)
	}
	err := query.Order(clause.OrderByColumn{Column: clause.Column{Table: "orders", Name: sort}, Desc: direction == "desc"}).Order("orders.id ASC").Find(&orders).Error
	return orders, err
}

// CreateOrder сохраняет поступление и возвращает заполненные сведения о получателе.
func (r *Repository) CreateOrder(order *models.Order) error {
	return r.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		return tx.Preload("Recipient").First(order, order.ID).Error
	})
}
func (r *Repository) UpdateOrder(id int64, number string, recipientID int64) (models.Order, error) {
	var order models.Order
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, id).Error; err != nil {
			return err
		}
		if err := tx.Model(&order).Updates(map[string]any{"order_number": number, "recipient_id": recipientID}).Error; err != nil {
			return err
		}
		return tx.Preload("Recipient").First(&order, id).Error
	})
	return order, err
}

// Issue блокирует строку до конца транзакции: из одновременных запросов успешен один.
func (r *Repository) Issue(id int64) (models.Order, error) {
	var order models.Order
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, id).Error; err != nil {
			return err
		}
		if order.Status != models.StatusInPVZ {
			return ErrAlreadyIssued
		}
		issued := time.Now().UTC()
		if issued.Before(order.ReceivedAt) {
			issued = order.ReceivedAt
		}
		if err := tx.Model(&order).Updates(map[string]any{"status": models.StatusIssued, "issued_at": issued}).Error; err != nil {
			return err
		}
		return tx.Preload("Recipient").First(&order, id).Error
	})
	return order, err
}
func (r *Repository) DeleteOrder(id int64) error {
	return deleteResult(r.DB.Delete(&models.Order{}, id))
}
func (r *Repository) Recipients(q, direction string) ([]models.Recipient, error) {
	items := []models.Recipient{}
	query := r.DB.Model(&models.Recipient{})
	if q != "" {
		pattern := literalPattern(q)
		query = query.Where("full_name ILIKE ? OR phone ILIKE ?", pattern, pattern)
	}
	err := query.Order(clause.OrderByColumn{Column: clause.Column{Name: "full_name"}, Desc: direction == "desc"}).Order("id ASC").Find(&items).Error
	return items, err
}
func (r *Repository) CreateRecipient(item *models.Recipient) error { return r.DB.Create(item).Error }
func (r *Repository) UpdateRecipient(id int64, name, phone string) (models.Recipient, error) {
	var item models.Recipient
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, id).Error; err != nil {
			return err
		}
		if err := tx.Model(&item).Updates(map[string]any{"full_name": name, "phone": phone}).Error; err != nil {
			return err
		}
		item.FullName = name
		item.Phone = phone
		return nil
	})
	return item, err
}
func (r *Repository) DeleteRecipient(id int64) error {
	return deleteResult(r.DB.Delete(&models.Recipient{}, id))
}
func deleteResult(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Statistics считает все показатели одним запросом, сохраняя согласованность снимка.
func (r *Repository) Statistics() (models.Statistics, error) {
	var stats models.Statistics
	err := r.DB.Model(&models.Order{}).Select("COUNT(*) AS total_orders, COUNT(*) FILTER (WHERE status = 'in_pvz') AS in_pvz, COUNT(*) FILTER (WHERE status = 'issued') AS issued, (SELECT COUNT(*) FROM users) AS total_users").Scan(&stats).Error
	return stats, err
}
