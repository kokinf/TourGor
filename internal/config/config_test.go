package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Создаёт временный файл настроек
func configFile(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Очищает влияние окружения на проверку настроек
func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"SERVER_HOST", "PORT", "WEB_DIR", "DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME", "DB_SSLMODE", "APP_ENV", "APP_ORIGIN", "AUTH_LOCAL_HTTP", "TRUSTED_PROXIES"} {
		old, exists := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if exists {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

const validConfig = "database:\n  host: localhost\n  user: synthetic\n  password: synthetic-secret\n  name: synthetic\n"

// Проверяет загрузку и проверку настроек
func TestLoadDefaultsAndEnvironment(t *testing.T) {
	clearConfigEnv(t)
	path := configFile(t, validConfig)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	wantWeb := filepath.Clean(filepath.Join(filepath.Dir(path), "../web"))
	if cfg.Server.WebDir != wantWeb || cfg.Server.Host != "127.0.0.1" || cfg.Server.ShutdownTimeout != 15*time.Second {
		t.Fatal("resource resolution or server defaults do not match the local launch contract")
	}
	t.Setenv("PORT", "9090")
	t.Setenv("DB_PASSWORD", "synthetic-env-secret")
	cfg, err = Load(path)
	if err != nil || cfg.Server.Port != "9090" || cfg.Database.Password != "synthetic-env-secret" {
		t.Fatal("environment overrides were not applied")
	}
}

// Проверяет отсутствие секретов в публичных данных
func TestLoadRejectsInvalidConfigWithoutSecrets(t *testing.T) {
	clearConfigEnv(t)
	for _, test := range []struct{ name, data string }{
		{"missing database", "server:\n  port: '8080'\n"},
		{"unknown field", validConfig + "unknown: synthetic-secret-marker\n"},
		{"malformed YAML", "database: [synthetic-secret-marker"},
		{"multiple documents", validConfig + "---\nserver: {}\n"},
		{"invalid port", validConfig + "server:\n  port: synthetic-secret-marker\n"},
		{"zero timeout", validConfig + "server:\n  read_timeout: 0s\n"},
		{"shutdown above limit", validConfig + "server:\n  shutdown_timeout: 16s\n"},
		{"invalid pool", strings.Replace(validConfig, "database:", "database:\n  max_open_conns: 1\n  max_idle_conns: 2", 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(configFile(t, test.data))
			if err == nil {
				t.Fatal("invalid configuration accepted")
			}
			if strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatal("configuration error exposes input values")
			}
		})
	}
}

// Проверяет отсутствие секретов в публичных данных
func TestLoadExplicitEmptySecretIsNotIgnored(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("DB_PASSWORD", "")
	if _, err := Load(configFile(t, validConfig)); err == nil {
		t.Fatal("explicitly empty environment secret fell back to the file")
	}
}

// Проверяет доверие только заданным прокси
func TestTrustedProxyConfiguration(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("TRUSTED_PROXIES", "")
	_, err := Load(configFile(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	// Конфигурация YAML принимает точные адреса прокси и заданные подсети
	data := validConfig + "server:\n  trusted_proxies: ['127.0.0.1', '::1', '10.42.0.0/24']\n"
	if err = os.Unsetenv("TRUSTED_PROXIES"); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(configFile(t, data)); err != nil {
		t.Fatal("valid trusted proxy configuration rejected:", err)
	}
	for _, value := range []string{"proxy.example.test", "*", "0.0.0.0/0", "::/0", "10.0.0.1:8080", "10.0.0.0/99"} {
		if _, err = Load(configFile(t, validConfig+"server:\n  trusted_proxies: ['"+value+"']\n")); err == nil {
			t.Fatal("unsafe proxy configuration accepted")
		}
	}
	t.Setenv("TRUSTED_PROXIES", "192.0.2.1, 2001:db8::1")
	cfg, err := Load(configFile(t, data))
	if err != nil || strings.Join(cfg.Server.TrustedProxies, ",") != "192.0.2.1,2001:db8::1" {
		t.Fatal("proxy environment override failed")
	}
	t.Setenv("TRUSTED_PROXIES", "")
	cfg, err = Load(configFile(t, data))
	if err != nil || len(cfg.Server.TrustedProxies) != 0 {
		t.Fatal("explicit empty proxy override must trust none")
	}
}
