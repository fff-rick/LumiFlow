package infragovernance_test

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	domainaccount "FluxFeed/internal/domain/account"
	infraaccount "FluxFeed/internal/infra/persistence/account"
	infragovernance "FluxFeed/internal/infra/persistence/governance"
	"FluxFeed/internal/infra/persistence/migration"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Use a disposable database: GOVERNANCE_MYSQL_TEST_DSN=root@tcp(127.0.0.1:13363)/fluxfeed_security_test?parseTime=true
func TestBootstrapAdminMySQL(t *testing.T) {
	dsn := os.Getenv("GOVERNANCE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("GOVERNANCE_MYSQL_TEST_DSN is not set")
	}
	open := func(t *testing.T) *gorm.DB {
		t.Helper()
		db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatal("cannot connect to bootstrap test database")
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sqlDB.Close() })
		var name string
		if err := db.Raw("SELECT DATABASE()").Scan(&name).Error; err != nil || !strings.HasPrefix(name, "fluxfeed_security_test") {
			t.Fatal("test requires a disposable fluxfeed_security_test database")
		}
		return db
	}
	db := open(t)
	if err := migration.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	account := func(t *testing.T) string {
		t.Helper()
		name := fmt.Sprintf("bootstrap-%d@example.test", time.Now().UnixNano())
		t.Cleanup(func() {
			db.Exec("DELETE FROM admin_user_role WHERE user_id IN (SELECT id FROM account WHERE account = ?)", name)
			db.Where("account = ?", name).Delete(&infraaccount.UserModel{})
		})
		return name
	}
	load := func(t *testing.T, name string) infraaccount.UserModel {
		t.Helper()
		var row infraaccount.UserModel
		if err := db.Where("account = ?", name).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	roles := func(t *testing.T, id int64) []int64 {
		t.Helper()
		var ids []int64
		if err := db.Model(&infragovernance.UserRoleModel{}).Where("user_id = ?", id).Order("role_id").Pluck("role_id", &ids).Error; err != nil {
			t.Fatal(err)
		}
		return ids
	}
	const password = "initial-bootstrap-password-123456"
	t.Run("create and preserve changed credentials status and permissions on restart", func(t *testing.T) {
		name := account(t)
		if err := infragovernance.EnsureAdmin(db, name, password); err != nil {
			t.Fatal(err)
		}
		row := load(t, name)
		if bcrypt.CompareHashAndPassword([]byte(row.Password), []byte(password)) != nil || row.Role != domainaccount.RoleAdmin || row.Status != domainaccount.StatusNormal {
			t.Fatal("new administrator was not securely initialized")
		}
		var super, reviewer infragovernance.RoleModel
		if err := db.Where("name = ?", "super_admin").Take(&super).Error; err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(roles(t, row.ID), []int64{super.ID}) {
			t.Fatal("new administrator is missing its super_admin binding")
		}
		if err := db.Where("name = ?", "reviewer").Take(&reviewer).Error; err != nil {
			t.Fatal(err)
		}
		hash, err := bcrypt.GenerateFromPassword([]byte("changed-password-123456"), bcrypt.DefaultCost)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&row).Updates(map[string]any{"password": string(hash), "status": domainaccount.StatusBanned, "role": "reviewer"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Where("user_id = ?", row.ID).Delete(&infragovernance.UserRoleModel{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&infragovernance.UserRoleModel{UserID: row.ID, RoleID: reviewer.ID}).Error; err != nil {
			t.Fatal(err)
		}
		before := load(t, name)
		// Reopen the database and run the same migration/bootstrap path as a process restart.
		restarted := open(t)
		if err := migration.AutoMigrate(restarted); err != nil {
			t.Fatal(err)
		}
		if err := infragovernance.EnsureAdmin(restarted, name, password); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, load(t, name)) || !reflect.DeepEqual(roles(t, row.ID), []int64{reviewer.ID}) {
			t.Fatal("restart overwrote an existing account or its permissions")
		}
	})
	t.Run("existing ordinary account cannot become administrator", func(t *testing.T) {
		name := account(t)
		row := infraaccount.UserModel{Account: name, Password: "existing-hash", Nickname: "Existing user", Status: domainaccount.StatusNormal, Role: domainaccount.RoleUser}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		before := load(t, name)
		if err := infragovernance.EnsureAdmin(db, name, password); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, load(t, name)) || len(roles(t, row.ID)) != 0 {
			t.Fatal("bootstrap escalated an existing user")
		}
	})
	t.Run("revoked admin binding is not restored by RBAC seed", func(t *testing.T) {
		name := account(t)
		if err := infragovernance.EnsureAdmin(db, name, password); err != nil {
			t.Fatal(err)
		}
		row := load(t, name)
		if err := db.Where("user_id = ?", row.ID).Delete(&infragovernance.UserRoleModel{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := migration.AutoMigrate(db); err != nil {
			t.Fatal(err)
		}
		if err := infragovernance.EnsureAdmin(db, name, password); err != nil {
			t.Fatal(err)
		}
		if len(roles(t, row.ID)) != 0 {
			t.Fatal("restart restored revoked administrator permissions")
		}
	})
	t.Run("concurrent startup creates exactly one account and binding", func(t *testing.T) {
		name := account(t)
		var wg sync.WaitGroup
		errors := make(chan error, 8)
		start := make(chan struct{})
		for i := 0; i < cap(errors); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errors <- infragovernance.EnsureAdmin(db, name, password)
			}()
		}
		close(start)
		wg.Wait()
		close(errors)
		for err := range errors {
			if err != nil {
				t.Fatal(err)
			}
		}
		row := load(t, name)
		var count int64
		if err := db.Model(&infraaccount.UserModel{}).Where("account = ?", name).Count(&count).Error; err != nil || count != 1 || len(roles(t, row.ID)) != 1 {
			t.Fatal("concurrent bootstrap produced an inconsistent account")
		}
	})
}
