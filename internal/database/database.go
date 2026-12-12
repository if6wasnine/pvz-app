// Package database подключает PostgreSQL, создаёт схему и демонстрационные записи.
package database

import (
	"errors"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"pvz-app/internal/models"
	"time"
)

// Open использует PostgreSQL-драйвер GORM на основе pgx. SQL и DSN не логируются.
func Open(dsn string) (*gorm.DB, error) {
	if dsn == "" {
		return nil, errors.New("не задан DATABASE_URL")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, errors.New("не удалось подключиться к PostgreSQL; проверьте DATABASE_URL и доступность БД")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, errors.New("не удалось подготовить соединение с БД")
	}
	sqlDB.SetMaxOpenConns(10)
	sqlDB.SetMaxIdleConns(5)
	sqlDB.SetConnMaxLifetime(time.Hour)
	return db, nil
}

// Migrate подготавливает таблицы, ключи и CHECK через GORM в одной транзакции.
func Migrate(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(72416501)").Error; err != nil {
			return err
		}
		return tx.AutoMigrate(&models.User{}, &models.Recipient{}, &models.Order{})
	})
}

// Seed заполняет только полностью пустую БД. Повторный запуск ничего не дописывает.
func Seed(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(72416501)").Error; err != nil {
			return err
		}
		for _, model := range []any{&models.User{}, &models.Recipient{}, &models.Order{}} {
			var count int64
			if err := tx.Model(model).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return nil
			}
		}
		for _, item := range []struct{ login, password, role string }{
			{"admin", "Admin-PVZ-2026", models.RoleAdmin}, {"employee", "Employee-PVZ-2026", models.RoleEmployee},
		} {
			hash, err := bcrypt.GenerateFromPassword([]byte(item.password), bcrypt.DefaultCost)
			if err != nil {
				return err
			}
			if err = tx.Create(&models.User{Login: item.login, PasswordHash: string(hash), Role: item.role}).Error; err != nil {
				return err
			}
		}
		recipients := []models.Recipient{
			{FullName: "Иванов Иван Иванович", Phone: "+7 (900) 100-20-30"},
			{FullName: "Петрова Анна Сергеевна", Phone: "+7 (900) 200-30-40"},
			{FullName: "Смирнов Алексей Олегович", Phone: "+7 (900) 300-40-50"},
			{FullName: "Кузнецова Мария Игоревна", Phone: "+7 (900) 400-50-60"},
		}
		if err := tx.Create(&recipients).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		for i := 0; i < 6; i++ {
			received := now.Add(-time.Duration(6-i) * 24 * time.Hour)
			order := models.Order{OrderNumber: []string{"PVZ-1001", "PVZ-1002", "PVZ-1003", "PVZ-1004", "PVZ-1005", "PVZ-1006"}[i], RecipientID: recipients[i%len(recipients)].ID, Status: models.StatusInPVZ, ReceivedAt: received}
			if i == 1 || i == 4 {
				issued := received.Add(6 * time.Hour)
				order.Status = models.StatusIssued
				order.IssuedAt = &issued
			}
			if err := tx.Create(&order).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
