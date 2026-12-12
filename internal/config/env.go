// Package config загружает локальные настройки запуска без выполнения команд оболочки.
package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// LoadEnvFile читает KEY=VALUE из .env. Уже заданное окружение имеет приоритет.
// Отсутствие файла допустимо: настройки можно передать обычными переменными окружения.
func LoadEnvFile(path string) error {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("не удалось прочитать файл настроек %s", path)
	}
	defer file.Close()
	values := make(map[string]string)
	scanner := bufio.NewScanner(file)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !validKey(key) {
			return fmt.Errorf("ошибка в %s, строка %d: ожидается ИМЯ=значение", path, lineNumber)
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"`) {
			decoded, err := strconv.Unquote(value)
			if err != nil {
				return fmt.Errorf("ошибка в %s, строка %d: проверьте кавычки", path, lineNumber)
			}
			value = decoded
		} else if strings.HasPrefix(value, "'") {
			if len(value) < 2 || !strings.HasSuffix(value, "'") {
				return fmt.Errorf("ошибка в %s, строка %d: проверьте кавычки", path, lineNumber)
			}
			value = value[1 : len(value)-1]
		} else if before, _, found := strings.Cut(value, " #"); found {
			value = strings.TrimSpace(before)
		}
		if strings.ContainsRune(value, 0) {
			return fmt.Errorf("ошибка в %s, строка %d: недопустимый символ", path, lineNumber)
		}
		values[key] = value
	}
	if scanner.Err() != nil {
		return fmt.Errorf("не удалось прочитать файл настроек %s: проверьте размер строк", path)
	}
	for key, value := range values {
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("не удалось загрузить настройку %s", key)
			}
		}
	}
	return nil
}

func validKey(key string) bool {
	if key == "" {
		return false
	}
	for i, char := range key {
		letter := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char == '_'
		if !letter && !(i > 0 && char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}
