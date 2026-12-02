package infradatabase

import (
	"database/sql"
	"fmt"
	"net/url"
	"strings"

	infraconfig "FluxFeed/internal/infra/config"

	_ "github.com/go-sql-driver/mysql"
)

// New 创建 MySQL 连接池，并用 Ping 提前验证配置是否可用。
func New(dbcfg infraconfig.DatabaseConfig) (*sql.DB, error) {
	// 固定 utf8mb4；由驱动转义参数，避免每条 SQL 的临时 prepare/close 往返。
	query := url.Values{"charset": {"utf8mb4"}, "parseTime": {"true"}, "loc": {"Local"}, "interpolateParams": {"true"}}
	if tlsMode := strings.TrimSpace(dbcfg.TLS); tlsMode != "" {
		query.Set("tls", tlsMode)
	}
	dsn := fmt.Sprintf(
		"%s:%s@tcp(%s:%d)/%s?%s",
		dbcfg.User,
		dbcfg.Password,
		dbcfg.Host,
		dbcfg.Port,
		dbcfg.Name,
		query.Encode(),
	)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}

	// 小项目使用固定连接池参数，后续可按压测结果调整。
	db.SetMaxIdleConns(10)
	db.SetMaxOpenConns(50)

	if err := db.Ping(); err != nil {
		return nil, err
	}

	return db, nil
}
