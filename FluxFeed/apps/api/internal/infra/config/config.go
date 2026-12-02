package infraconfig

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

var ErrEmptyConfigPath = errors.New("config file path is empty")
var ErrReadConfigFailed = errors.New("read config file failed")
var ErrUnmarshalConfigFailed = errors.New("unmarshal config failed")
var ErrInvalidProductionConfig = errors.New("invalid production config")

// LoadConfig 读取 YAML 配置文件，并反序列化为应用启动配置。
func LoadConfig(path string) (*Config, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, ErrEmptyConfigPath
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrReadConfigFailed
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(content, cfg); err != nil {
		return nil, ErrUnmarshalConfigFailed
	}
	if err := applyEnvironment(cfg); err != nil {
		return nil, err
	}
	if err := validateProduction(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func applyEnvironment(cfg *Config) error {
	setString(&cfg.Environment, "FLUXFEED_ENV")
	setString(&cfg.Admin.Account, "ADMIN")
	setString(&cfg.Database.Host, "FLUXFEED_DATABASE_HOST")
	setString(&cfg.Database.User, "FLUXFEED_DATABASE_USER")
	setString(&cfg.Database.Name, "FLUXFEED_DATABASE_NAME")
	setString(&cfg.Database.TLS, "FLUXFEED_DATABASE_TLS")
	setString(&cfg.Redis.Addr, "FLUXFEED_REDIS_ADDR")
	setString(&cfg.Redis.TLSServerName, "FLUXFEED_REDIS_TLS_SERVER_NAME")
	setString(&cfg.Kafka.Username, "FLUXFEED_KAFKA_USERNAME")
	setString(&cfg.Kafka.TLSServerName, "FLUXFEED_KAFKA_TLS_SERVER_NAME")
	setString(&cfg.Auth.PublicURL, "FLUXFEED_PUBLIC_URL")
	setString(&cfg.Auth.SMTP.Host, "FLUXFEED_SMTP_HOST")
	setString(&cfg.Auth.SMTP.Username, "FLUXFEED_SMTP_USERNAME")
	setString(&cfg.Auth.SMTP.From, "FLUXFEED_SMTP_FROM")
	setString(&cfg.Auth.SMTP.TLSMode, "FLUXFEED_SMTP_TLS_MODE")
	setString(&cfg.Auth.Google.ClientID, "FLUXFEED_GOOGLE_CLIENT_ID")
	setString(&cfg.Auth.GitHub.ClientID, "FLUXFEED_GITHUB_CLIENT_ID")
	for _, secret := range []struct {
		name   string
		target *string
	}{
		{"FLUXFEED_JWT_SECRET", &cfg.JWT.Secret},
		{"FLUXFEED_INTERNAL_TOKEN", &cfg.Internal.Token},
		{"ADMIN_PW", &cfg.Admin.Password},
		{"FLUXFEED_DATABASE_PASSWORD", &cfg.Database.Password},
		{"FLUXFEED_REDIS_PASSWORD", &cfg.Redis.Password},
		{"FLUXFEED_KAFKA_PASSWORD", &cfg.Kafka.Password},
		{"FLUXFEED_RABBITMQ_URL", &cfg.RabbitMQ.URL},
		{"FLUXFEED_SMTP_PASSWORD", &cfg.Auth.SMTP.Password},
		{"FLUXFEED_GOOGLE_CLIENT_SECRET", &cfg.Auth.Google.ClientSecret},
		{"FLUXFEED_GITHUB_CLIENT_SECRET", &cfg.Auth.GitHub.ClientSecret},
	} {
		if err := setSecret(secret.target, secret.name); err != nil {
			return err
		}
	}

	if (cfg.Admin.Account == "") != (cfg.Admin.Password == "") {
		return errors.New("ADMIN and ADMIN_PW must be configured together")
	}

	if raw, ok := os.LookupEnv("FLUXFEED_KAFKA_BROKERS"); ok {
		cfg.Kafka.Brokers = splitNonEmpty(raw)
	}
	for name, target := range map[string]*int{
		"FLUXFEED_DATABASE_PORT": &cfg.Database.Port,
		"FLUXFEED_REDIS_DB":      &cfg.Redis.DB,
		"FLUXFEED_SMTP_PORT":     &cfg.Auth.SMTP.Port,
	} {
		if raw, ok := os.LookupEnv(name); ok {
			value, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return fmt.Errorf("%s must be an integer", name)
			}
			*target = value
		}
	}
	for name, target := range map[string]*bool{
		"FLUXFEED_REDIS_TLS": &cfg.Redis.TLS,
		"FLUXFEED_KAFKA_TLS": &cfg.Kafka.TLS,
	} {
		if raw, ok := os.LookupEnv(name); ok {
			value, err := strconv.ParseBool(strings.TrimSpace(raw))
			if err != nil {
				return fmt.Errorf("%s must be a boolean", name)
			}
			*target = value
		}
	}
	if err := validateAuthConfig(cfg); err != nil {
		return err
	}
	return nil
}

func validateAuthConfig(cfg *Config) error {
	if cfg.Auth.PublicURL == "" {
		cfg.Auth.PublicURL = "http://localhost:5173"
	}
	publicURL, err := url.Parse(cfg.Auth.PublicURL)
	if err != nil || publicURL.Host == "" || (publicURL.Scheme != "http" && publicURL.Scheme != "https") {
		return errors.New("auth public_url must be an absolute http or https URL")
	}
	pairs := []struct{ name, first, second string }{
		{"Google OAuth", cfg.Auth.Google.ClientID, cfg.Auth.Google.ClientSecret},
		{"GitHub OAuth", cfg.Auth.GitHub.ClientID, cfg.Auth.GitHub.ClientSecret},
	}
	for _, pair := range pairs {
		if (pair.first == "") != (pair.second == "") {
			return fmt.Errorf("%s client id and secret must be configured together", pair.name)
		}
	}
	smtpValues := []string{cfg.Auth.SMTP.Host, cfg.Auth.SMTP.From}
	configured := false
	for _, value := range smtpValues {
		configured = configured || strings.TrimSpace(value) != ""
	}
	if configured && (cfg.Auth.SMTP.Host == "" || cfg.Auth.SMTP.From == "" || cfg.Auth.SMTP.Port <= 0) {
		return errors.New("SMTP host, port and from must be configured together")
	}
	if configured {
		if _, err := mail.ParseAddress(cfg.Auth.SMTP.From); err != nil {
			return errors.New("SMTP from must be a valid email address or name <email> value")
		}
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.Auth.SMTP.TLSMode))
	if configured && mode != "starttls" && mode != "implicit" {
		return errors.New("SMTP tls_mode must be starttls or implicit")
	}
	if (cfg.Auth.SMTP.Username == "") != (cfg.Auth.SMTP.Password == "") {
		return errors.New("SMTP username and password must be configured together")
	}
	return nil
}

func validateProduction(cfg *Config) error {
	switch strings.ToLower(strings.TrimSpace(cfg.Environment)) {
	case "", "development", "test", "performance":
		return nil
	case "production":
	default:
		return fmt.Errorf("%w: FLUXFEED_ENV must be development, test, performance or production", ErrInvalidProductionConfig)
	}
	invalid := make([]string, 0)
	if weakSecret(cfg.JWT.Secret, 32) {
		invalid = append(invalid, "FLUXFEED_JWT_SECRET must contain at least 32 characters and must not use development or placeholder values")
	}
	if weakSecret(cfg.Internal.Token, 32) {
		invalid = append(invalid, "FLUXFEED_INTERNAL_TOKEN must contain at least 32 characters and must not use development or placeholder values")
	}
	if weakSecret(cfg.Database.Password, 16) {
		invalid = append(invalid, "FLUXFEED_DATABASE_PASSWORD must contain at least 16 characters and must not use development or placeholder values")
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Database.User), "root") || strings.TrimSpace(cfg.Database.User) == "" {
		invalid = append(invalid, "FLUXFEED_DATABASE_USER must be a non-root account")
	}
	if tlsMode := strings.ToLower(strings.TrimSpace(cfg.Database.TLS)); tlsMode == "" || tlsMode == "false" || tlsMode == "skip-verify" || tlsMode == "preferred" {
		invalid = append(invalid, "FLUXFEED_DATABASE_TLS must enable certificate-verified TLS")
	}
	if weakSecret(cfg.Redis.Password, 16) {
		invalid = append(invalid, "FLUXFEED_REDIS_PASSWORD must contain at least 16 characters and must not use development or placeholder values")
	}
	if !cfg.Redis.TLS {
		invalid = append(invalid, "FLUXFEED_REDIS_TLS must be true")
	}
	if len(cfg.Kafka.Brokers) > 0 && (strings.TrimSpace(cfg.Kafka.Username) == "" || weakSecret(cfg.Kafka.Password, 16)) {
		invalid = append(invalid, "Kafka requires a username and a non-development password of at least 16 characters")
	}
	if len(cfg.Kafka.Brokers) > 0 && !cfg.Kafka.TLS {
		invalid = append(invalid, "FLUXFEED_KAFKA_TLS must be true when Kafka is enabled")
	}
	if raw := strings.TrimSpace(cfg.RabbitMQ.URL); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.User == nil {
			invalid = append(invalid, "FLUXFEED_RABBITMQ_URL must contain credentials")
		} else {
			password, hasPassword := parsed.User.Password()
			if strings.EqualFold(parsed.User.Username(), "guest") || !hasPassword || weakSecret(password, 16) {
				invalid = append(invalid, "RabbitMQ requires a non-guest user and a non-development password of at least 16 characters")
			}
			if !strings.EqualFold(parsed.Scheme, "amqps") {
				invalid = append(invalid, "RabbitMQ must use amqps in production")
			}
		}
	}
	if (cfg.Admin.Account == "") != (cfg.Admin.Password == "") {
		invalid = append(invalid, "ADMIN and ADMIN_PW must be configured together")
	} else if cfg.Admin.Account != "" && (strings.EqualFold(cfg.Admin.Account, "admin@lumiflow.test") || weakSecret(cfg.Admin.Password, 16) || len(cfg.Admin.Password) > 72) {
		invalid = append(invalid, "bootstrap ADMIN must not use the development account; ADMIN_PW must contain 16..72 bytes and must not use development or placeholder values")
	}

	authEnabled := cfg.Auth.SMTP.Host != "" || cfg.Auth.Google.ClientID != "" || cfg.Auth.GitHub.ClientID != ""
	if authEnabled && !strings.HasPrefix(strings.ToLower(cfg.Auth.PublicURL), "https://") {
		invalid = append(invalid, "FLUXFEED_PUBLIC_URL must use https when account recovery or OAuth is enabled")
	}
	if len(invalid) > 0 {
		return fmt.Errorf("%w: %s", ErrInvalidProductionConfig, strings.Join(invalid, "; "))
	}
	return nil
}

func setString(target *string, name string) {
	if value, ok := os.LookupEnv(name); ok {
		*target = strings.TrimSpace(value)
	}
}

func splitNonEmpty(raw string) []string {
	values := make([]string, 0)
	for _, value := range strings.Split(raw, ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

// setSecret supports mounted Docker/Kubernetes secret files without logging their contents.
func setSecret(target *string, name string) error {
	path, fromFile := os.LookupEnv(name + "_FILE")
	if !fromFile {
		setString(target, name)
		return nil
	}
	if _, direct := os.LookupEnv(name); direct {
		return fmt.Errorf("configure only one of %s and %s_FILE", name, name)
	}
	content, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return fmt.Errorf("%s_FILE could not be read", name)
	}
	value := strings.TrimSpace(string(content))
	if value == "" {
		return fmt.Errorf("%s_FILE must not be empty", name)
	}
	*target = value
	return nil
}

func weakSecret(value string, minimum int) bool {
	value = strings.TrimSpace(value)
	if len(value) < minimum {
		return true
	}
	lower := strings.ToLower(value)
	for _, prefix := range []string{"replace_", "replace-with-", "generate_"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	switch lower {
	case "fluxfeed-development-jwt-secret-1234567890", "fluxfeed-development-internal-token-123456", "adminpassword123!", "fluxfeed-password", "fluxfeed-redis-password", "dev-internal-service-token-change-me", "dev-media-callback-token-change-me", "dev-app-jwt-secret-change-me", "dev-token-secret-change-me":
		return true
	}
	return false
}
