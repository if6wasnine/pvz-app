package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clearEnv(t *testing.T, key string) {
	t.Helper()
	old, present := os.LookupEnv(key)
	os.Unsetenv(key)
	t.Cleanup(func() {
		if present {
			os.Setenv(key, old)
		} else {
			os.Unsetenv(key)
		}
	})
}

func TestLoadEnvFile(t *testing.T) {
	const key = "PVZ_CONFIG_TEST_VALUE"
	for _, item := range []struct{ name, input, want string }{
		{"simple", key + "=value\n", "value"},
		{"quoted", key + `="value with spaces"`, "value with spaces"},
		{"single_quotes", key + "='value # retained'", "value # retained"},
		{"comments", "# comment\n\n" + key + " = value # comment\n", "value"},
		{"export", "export " + key + "=value\r\n", "value"},
		{"literal_shell", key + "=literal-$(printf-executed)", "literal-$(printf-executed)"},
	} {
		t.Run(item.name, func(t *testing.T) {
			clearEnv(t, key)
			path := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(path, []byte(item.input), 0600); err != nil {
				t.Fatal(err)
			}
			if err := LoadEnvFile(path); err != nil {
				t.Fatal(err)
			}
			if got := os.Getenv(key); got != item.want {
				t.Fatalf("got %q, want %q", got, item.want)
			}
		})
	}
}

func TestEnvironmentTakesPriority(t *testing.T) {
	t.Setenv("PVZ_CONFIG_TEST_PRIORITY", "environment")
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("PVZ_CONFIG_TEST_PRIORITY=file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := LoadEnvFile(path); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("PVZ_CONFIG_TEST_PRIORITY") != "environment" {
		t.Fatal("existing environment was overwritten")
	}
}

func TestMissingEnvFile(t *testing.T) {
	if err := LoadEnvFile(filepath.Join(t.TempDir(), ".env")); err != nil {
		t.Fatal(err)
	}
}

func TestMalformedEnvDoesNotLeakOrPartiallyApply(t *testing.T) {
	const key = "PVZ_CONFIG_TEST_PARTIAL"
	for i, badLine := range []string{"bad-secret-line", `BROKEN="private-secret`, "1INVALID=private-secret"} {
		t.Run(fmt.Sprintf("case_%d", i), func(t *testing.T) {
			clearEnv(t, key)
			path := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(path, []byte(key+"=should-not-be-set\n"+badLine), 0600); err != nil {
				t.Fatal(err)
			}
			err := LoadEnvFile(path)
			if err == nil {
				t.Fatal("malformed settings accepted")
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatal("error contains setting contents")
			}
			if _, exists := os.LookupEnv(key); exists {
				t.Fatal("part of malformed file was applied")
			}
		})
	}
}
