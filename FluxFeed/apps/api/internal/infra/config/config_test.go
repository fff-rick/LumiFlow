package infraconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKafkaConfigLoadsFromApplicationConfigs(t *testing.T) {
	for _, path := range []string{
		"../../../configs/config.yaml",
		"../../../configs/config.docker.yaml",
		"../../../configs/config.performance.yaml",
	} {
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("LoadConfig(%s): %v", path, err)
		}
		if len(cfg.Kafka.Brokers) != 1 || cfg.Kafka.VideoTopic == "" ||
			cfg.Kafka.FanoutGroup == cfg.Kafka.EmbeddingGroup || cfg.Kafka.RecommendationGroup == cfg.Kafka.FeatureGroup ||
			cfg.Governance.RequestTimeout == "" || cfg.Governance.RateLimitRPS <= 0 {
			t.Fatalf("unexpected Kafka config from %s: %+v", path, cfg.Kafka)
		}
	}
}

func TestEnvironmentOverridesSecrets(t *testing.T) {
	t.Setenv("FLUXFEED_JWT_SECRET", "jwt-from-environment")
	t.Setenv("FLUXFEED_INTERNAL_TOKEN", "internal-from-environment")
	t.Setenv("FLUXFEED_DATABASE_PASSWORD", "database-from-environment")
	t.Setenv("FLUXFEED_REDIS_PASSWORD", "redis-from-environment")
	t.Setenv("FLUXFEED_RABBITMQ_URL", "amqp://fluxfeed:secret@rabbitmq:5672/")
	t.Setenv("ADMIN", "bootstrap-admin")
	t.Setenv("ADMIN_PW", "admin-password")

	cfg := &Config{}
	if err := applyEnvironment(cfg); err != nil {
		t.Fatalf("applyEnvironment: %v", err)
	}
	if cfg.JWT.Secret != "jwt-from-environment" || cfg.Internal.Token != "internal-from-environment" ||
		cfg.Database.Password != "database-from-environment" || cfg.Redis.Password != "redis-from-environment" ||
		cfg.RabbitMQ.URL != "amqp://fluxfeed:secret@rabbitmq:5672/" || cfg.Admin.Account != "bootstrap-admin" || cfg.Admin.Password != "admin-password" {
		t.Fatalf("environment secrets were not applied: %+v", cfg)
	}
}

func TestAdminEnvironmentMustBeComplete(t *testing.T) {
	t.Setenv("ADMIN", "bootstrap-admin")
	t.Setenv("ADMIN_PW", "")
	if err := applyEnvironment(&Config{}); err == nil {
		t.Fatal("expected incomplete admin configuration to fail")
	}
}

func TestAuthEnvironmentAndPartialConfiguration(t *testing.T) {
	t.Setenv("FLUXFEED_PUBLIC_URL", "https://fluxfeed.example")
	t.Setenv("FLUXFEED_GOOGLE_CLIENT_ID", "google-client")
	t.Setenv("FLUXFEED_GOOGLE_CLIENT_SECRET", "google-secret")
	t.Setenv("FLUXFEED_SMTP_HOST", "smtp.example.com")
	t.Setenv("FLUXFEED_SMTP_PORT", "465")
	t.Setenv("FLUXFEED_SMTP_FROM", "FluxFeed <no-reply@example.com>")
	t.Setenv("FLUXFEED_SMTP_TLS_MODE", "implicit")
	cfg := &Config{}
	if err := applyEnvironment(cfg); err != nil {
		t.Fatalf("apply auth environment: %v", err)
	}
	if cfg.Auth.PublicURL != "https://fluxfeed.example" || cfg.Auth.SMTP.Port != 465 || cfg.Auth.Google.ClientID != "google-client" {
		t.Fatalf("auth environment was not applied: %+v", cfg.Auth)
	}

	t.Setenv("FLUXFEED_GOOGLE_CLIENT_SECRET", "")
	if err := applyEnvironment(&Config{}); err == nil {
		t.Fatal("expected partial OAuth configuration to fail")
	}
}

func TestAuthRejectsInvalidSMTPFrom(t *testing.T) {
	config := &Config{Auth: AuthConfig{SMTP: SMTPConfig{
		Host: "smtp.example.com", Port: 587, From: "FluxFeed no-reply@example.com", TLSMode: "starttls",
	}}}
	if err := validateAuthConfig(config); err == nil {
		t.Fatal("expected invalid SMTP from error")
	}
}

func TestProductionRejectsWeakOrInsecureConfig(t *testing.T) {
	cfg := &Config{
		Environment: "production",
		JWT:         JWTConfig{Secret: "short"},
		Internal:    InternalConfig{Token: "short"},
		Database:    DatabaseConfig{User: "root"},
		RabbitMQ:    RabbitMQConfig{URL: "amqp://guest:guest@rabbitmq:5672/"},
	}
	if err := validateProduction(cfg); !errors.Is(err, ErrInvalidProductionConfig) {
		t.Fatalf("expected production config error, got %v", err)
	}
}

func TestProductionAcceptsInjectedSecureConfig(t *testing.T) {
	strongSecret := strings.Repeat("a", 32)
	cfg := &Config{
		Environment: "production",
		JWT:         JWTConfig{Secret: strongSecret},
		Internal:    InternalConfig{Token: strongSecret},
		Database:    DatabaseConfig{User: "fluxfeed", Password: strongSecret, TLS: "true"},
		Redis:       RedisConfig{Password: strongSecret, TLS: true},
		Kafka:       KafkaConfig{Brokers: []string{"kafka:9093"}, Username: "fluxfeed", Password: strongSecret, TLS: true},
		RabbitMQ:    RabbitMQConfig{URL: "amqps://fluxfeed:" + strongSecret + "@rabbitmq:5671/"},
	}
	if err := validateProduction(cfg); err != nil {
		t.Fatalf("validateProduction: %v", err)
	}
}

func secureProductionConfig() *Config {
	secret := strings.Repeat("a", 64)
	return &Config{Environment: "production", JWT: JWTConfig{Secret: secret}, Internal: InternalConfig{Token: secret}, Database: DatabaseConfig{User: "fluxfeed", Password: secret, TLS: "true"}, Redis: RedisConfig{Password: secret, TLS: true}}
}

func TestProductionRejectsPublishedSecretsAndBootstrapDefaults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Config)
	}{
		{"published JWT", func(c *Config) { c.JWT.Secret = "fluxfeed-development-jwt-secret-1234567890" }},
		{"published internal token", func(c *Config) { c.Internal.Token = "fluxfeed-development-internal-token-123456" }},
		{"published database password", func(c *Config) { c.Database.Password = "fluxfeed-password" }},
		{"published redis password", func(c *Config) { c.Redis.Password = "fluxfeed-redis-password" }},
		{"long placeholder", func(c *Config) { c.JWT.Secret = "REPLACE_WITH_A_LONG_RANDOM_JWT_SECRET" }},
		{"default admin", func(c *Config) {
			c.Admin = AdminConfig{Account: "admin@lumiflow.test", Password: strings.Repeat("z", 32)}
		}},
		{"default admin password", func(c *Config) { c.Admin = AdminConfig{Account: "operator@example.com", Password: "AdminPassword123!"} }},
		{"oversize bcrypt password", func(c *Config) {
			c.Admin = AdminConfig{Account: "operator@example.com", Password: strings.Repeat("z", 73)}
		}},
		{"misspelled environment", func(c *Config) { c.Environment = "prod" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := secureProductionConfig()
			tc.change(cfg)
			if err := validateProduction(cfg); !errors.Is(err, ErrInvalidProductionConfig) {
				t.Fatalf("unsafe configuration accepted: %v", err)
			}
		})
	}
	cfg := secureProductionConfig()
	cfg.Admin = AdminConfig{Account: "operator@example.com", Password: strings.Repeat("z", 32)}
	if err := validateProduction(cfg); err != nil {
		t.Fatalf("injected bootstrap rejected: %v", err)
	}
}

func TestSecretFileLoadingAndRedactedFailures(t *testing.T) {
	const name = "FLUXFEED_JWT_SECRET"
	t.Setenv(name, "")
	os.Unsetenv(name)
	path := filepath.Join(t.TempDir(), "secret")
	const secret = "sensitive-value-never-include-in-errors"
	if err := os.WriteFile(path, []byte(secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(name+"_FILE", path)
	cfg := &Config{}
	if err := applyEnvironment(cfg); err != nil || cfg.JWT.Secret != secret {
		t.Fatalf("file loading failed: %v", err)
	}
	t.Setenv(name, secret)
	if err := applyEnvironment(&Config{}); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("ambiguous configuration must fail without disclosing values")
	}
	os.Unsetenv(name)
	for _, value := range []string{"", filepath.Join(t.TempDir(), "missing")} {
		t.Setenv(name+"_FILE", value)
		if err := applyEnvironment(&Config{}); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("unreadable secret must fail without disclosing values")
		}
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(name+"_FILE", path)
	if err := applyEnvironment(&Config{}); err == nil {
		t.Fatal("empty secret file accepted")
	}
}
