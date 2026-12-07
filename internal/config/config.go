package config

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server     ServerConfig     `yaml:"server"`
	Database   DatabaseConfig   `yaml:"database"`
	Auth       AuthConfig       `yaml:"auth"`
	Storage    StorageConfig    `yaml:"storage"`
	Operations OperationsConfig `yaml:"operations"`
}
type OperationsConfig struct {
	Root           string `yaml:"root"`
	RequestLogDays int    `yaml:"request_log_days"`
	AuditDays      int    `yaml:"audit_days"`
}
type StorageConfig struct {
	Root         string `yaml:"root"`
	MaxFileBytes int64  `yaml:"max_file_bytes"`
	MaxDocuments int    `yaml:"max_documents"`
}

type AuthConfig struct {
	Environment string `yaml:"environment"`
	Origin      string `yaml:"origin"`
	LocalHTTP   bool   `yaml:"local_http"`
	BcryptCost  int    `yaml:"bcrypt_cost"`
}

type ServerConfig struct {
	TrustedProxies    []string      `yaml:"trusted_proxies"`
	ImageHosts        []string      `yaml:"image_hosts"`
	Host              string        `yaml:"host"`
	Port              string        `yaml:"port"`
	WebDir            string        `yaml:"web_dir"`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	ReadTimeout       time.Duration `yaml:"read_timeout"`
	WriteTimeout      time.Duration `yaml:"write_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout   time.Duration `yaml:"shutdown_timeout"`
}

type DatabaseConfig struct {
	Host            string        `yaml:"host"`
	Port            string        `yaml:"port"`
	User            string        `yaml:"user"`
	Password        string        `yaml:"password"`
	Name            string        `yaml:"name"`
	SSLMode         string        `yaml:"sslmode"`
	ConnectTimeout  time.Duration `yaml:"connect_timeout"`
	QueryTimeout    time.Duration `yaml:"query_timeout"`
	MaxOpenConns    int           `yaml:"max_open_conns"`
	MaxIdleConns    int           `yaml:"max_idle_conns"`
	ConnMaxLifetime time.Duration `yaml:"conn_max_lifetime"`
}

// Формирует строку подключения с безопасным экранированием
func (db DatabaseConfig) ConnectionString() string {
	u := url.URL{Scheme: "postgres", Host: net.JoinHostPort(db.Host, db.Port), User: url.UserPassword(db.User, db.Password), Path: "/" + db.Name}
	query := url.Values{}
	if strings.HasPrefix(db.Host, "/") {
		u.Host = ""
		query.Set("host", db.Host)
		query.Set("port", db.Port)
	}
	query.Set("sslmode", db.SSLMode)
	query.Set("connect_timeout", strconv.FormatInt(max(1, int64(db.ConnectTimeout.Seconds())), 10))
	query.Set("statement_timeout", strconv.FormatInt(max(1, db.QueryTimeout.Milliseconds()), 10))
	u.RawQuery = query.Encode()
	return u.String()
}

// Загружает настройки или останавливает запуск при ошибке
func MustLoad() *Config {
	configPath := "configs/config.yaml"
	if envPath := os.Getenv("CONFIG_PATH"); envPath != "" {
		configPath = envPath
	}

	cfg, err := Load(configPath)
	if err != nil {
		log.Fatal(err)
	}
	return cfg
}

// Load разрешает пути ресурсов относительно файла конфигурации
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open configuration file")
	}
	defer f.Close()
	cfg := Config{
		Operations: OperationsConfig{Root: "../operations", RequestLogDays: 14, AuditDays: 90},
		Storage:    StorageConfig{Root: "../private-documents", MaxFileBytes: 10 << 20, MaxDocuments: 10},
		Auth:       AuthConfig{Environment: "development", Origin: "http://localhost:8080", LocalHTTP: true, BcryptCost: 12},
		Server: ServerConfig{
			ImageHosts: []string{"images.unsplash.com"},
			Host:       "127.0.0.1", Port: "8080", WebDir: "../web",
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
			WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
			ShutdownTimeout: 15 * time.Second,
		},
		Database: DatabaseConfig{
			QueryTimeout: 5 * time.Second,
			Port:         "5432", SSLMode: "disable", ConnectTimeout: 5 * time.Second,
			MaxOpenConns: 10, MaxIdleConns: 5, ConnMaxLifetime: 30 * time.Minute,
		},
	}
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, errors.New("invalid configuration YAML")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("configuration must contain one YAML document")
	}
	for name, field := range map[string]*string{
		"SERVER_HOST": &cfg.Server.Host, "PORT": &cfg.Server.Port, "WEB_DIR": &cfg.Server.WebDir,
		"DB_HOST": &cfg.Database.Host, "DB_PORT": &cfg.Database.Port,
		"DB_USER": &cfg.Database.User, "DB_PASSWORD": &cfg.Database.Password,
		"DB_NAME": &cfg.Database.Name, "DB_SSLMODE": &cfg.Database.SSLMode,
		"APP_ENV": &cfg.Auth.Environment, "APP_ORIGIN": &cfg.Auth.Origin,
		"STORAGE_ROOT":    &cfg.Storage.Root,
		"OPERATIONS_ROOT": &cfg.Operations.Root,
	} {
		if value, exists := os.LookupEnv(name); exists {
			*field = value
		}
	}
	if value, exists := os.LookupEnv("TRUSTED_PROXIES"); exists {
		cfg.Server.TrustedProxies = nil
		if strings.TrimSpace(value) != "" {
			for _, proxy := range strings.Split(value, ",") {
				cfg.Server.TrustedProxies = append(cfg.Server.TrustedProxies, strings.TrimSpace(proxy))
			}
		}
	}
	if value, exists := os.LookupEnv("AUTH_LOCAL_HTTP"); exists {
		cfg.Auth.LocalHTTP, err = strconv.ParseBool(value)
		if err != nil {
			return nil, errors.New("AUTH_LOCAL_HTTP must be a boolean")
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(cfg.Server.WebDir) {
		cfg.Server.WebDir = filepath.Join(filepath.Dir(path), cfg.Server.WebDir)
	}
	cfg.Server.WebDir, err = filepath.Abs(cfg.Server.WebDir)
	if err != nil {
		return nil, errors.New("cannot resolve web_dir")
	}
	if !filepath.IsAbs(cfg.Storage.Root) {
		cfg.Storage.Root = filepath.Join(filepath.Dir(path), cfg.Storage.Root)
	}
	cfg.Storage.Root, err = filepath.Abs(cfg.Storage.Root)
	if err != nil {
		return nil, errors.New("cannot resolve storage root")
	}
	if !filepath.IsAbs(cfg.Operations.Root) {
		cfg.Operations.Root = filepath.Join(filepath.Dir(path), cfg.Operations.Root)
	}
	cfg.Operations.Root, err = filepath.Abs(cfg.Operations.Root)
	if err != nil {
		return nil, errors.New("cannot resolve operations root")
	}
	for _, paths := range [][2]string{{cfg.Server.WebDir, cfg.Operations.Root}, {cfg.Storage.Root, cfg.Operations.Root}, {cfg.Operations.Root, cfg.Storage.Root}} {
		rel, e := filepath.Rel(paths[0], paths[1])
		if e != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return nil, errors.New("operations must be outside web and separate from documents")
		}
	}
	relative, err := filepath.Rel(cfg.Server.WebDir, cfg.Storage.Root)
	if err != nil || relative == "." || (!strings.HasPrefix(relative, ".."+string(filepath.Separator)) && relative != "..") {
		return nil, errors.New("storage root must be outside web root")
	}
	return &cfg, nil
}

// Проверяет допустимость входных данных
func (c *Config) Validate() error {
	for _, proxy := range c.Server.TrustedProxies {
		if ip := net.ParseIP(proxy); ip != nil && !ip.IsUnspecified() {
			continue
		}
		_, network, err := net.ParseCIDR(proxy)
		if err != nil {
			return errors.New("server.trusted_proxies requires explicit IP addresses or CIDRs")
		}
		bits, _ := network.Mask.Size()
		if bits == 0 {
			return errors.New("server.trusted_proxies must not trust every address")
		}
	}

	if c.Operations.Root == "" || c.Operations.RequestLogDays < 1 || c.Operations.RequestLogDays > 3650 || c.Operations.AuditDays < 1 || c.Operations.AuditDays > 3650 {
		return errors.New("invalid operations retention settings")
	}
	for _, host := range c.Server.ImageHosts {
		if host == "" || strings.ContainsAny(host, "/:\\'\"; \r\n\t") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
			return errors.New("invalid image hostname")
		}
		for _, char := range host {
			if !((char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '.' || char == '-') {
				return errors.New("invalid image hostname")
			}
		}
	}
	if strings.TrimSpace(c.Storage.Root) == "" || c.Storage.MaxFileBytes < 1 || c.Storage.MaxFileBytes > 10<<20 || c.Storage.MaxDocuments < 1 || c.Storage.MaxDocuments > 100 {
		return errors.New("invalid private storage settings")
	}
	if c.Auth.Environment != "development" && c.Auth.Environment != "production" {
		return errors.New("auth.environment must be development or production")
	}
	u, err := url.Parse(c.Auth.Origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return errors.New("auth.origin must be an origin without path, credentials or query")
	}
	if c.Auth.LocalHTTP {
		ip := net.ParseIP(u.Hostname())
		if c.Auth.Environment == "production" || u.Scheme != "http" || (u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())) {
			return errors.New("local HTTP authentication requires a loopback development origin")
		}
	} else if u.Scheme != "https" {
		return errors.New("secure authentication requires an HTTPS origin")
	}
	if c.Auth.BcryptCost < 4 || c.Auth.BcryptCost > 31 || (c.Auth.Environment == "production" && c.Auth.BcryptCost < 12) {
		return errors.New("auth.bcrypt_cost is invalid")
	}
	for name, value := range map[string]string{
		"server.host": c.Server.Host, "server.web_dir": c.Server.WebDir,
		"database.host": c.Database.Host, "database.user": c.Database.User,
		"database.password": c.Database.Password, "database.name": c.Database.Name,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s is required", name)
		}
	}
	for name, value := range map[string]string{"server.port": c.Server.Port, "database.port": c.Database.Port} {
		port, err := strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("%s must be between 1 and 65535", name)
		}
	}
	switch c.Database.SSLMode {
	case "disable", "require", "verify-ca", "verify-full":
	default:
		return errors.New("database.sslmode is invalid")
	}
	for name, value := range map[string]time.Duration{
		"server.read_header_timeout": c.Server.ReadHeaderTimeout,
		"server.read_timeout":        c.Server.ReadTimeout, "server.write_timeout": c.Server.WriteTimeout,
		"server.idle_timeout": c.Server.IdleTimeout, "server.shutdown_timeout": c.Server.ShutdownTimeout,
		"database.connect_timeout": c.Database.ConnectTimeout, "database.conn_max_lifetime": c.Database.ConnMaxLifetime,
		"database.query_timeout": c.Database.QueryTimeout,
	} {
		if value <= 0 {
			return fmt.Errorf("%s must be positive", name)
		}
	}
	if c.Server.ShutdownTimeout > 15*time.Second {
		return errors.New("server.shutdown_timeout must not exceed 15s")
	}
	if c.Database.MaxOpenConns < 1 || c.Database.MaxIdleConns < 0 || c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		return errors.New("database pool limits are invalid")
	}
	return nil
}
