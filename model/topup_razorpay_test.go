package model

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestRazorpaySettlementDatabaseMatrix(t *testing.T) {
	databases := []struct {
		name string
		kind common.DatabaseType
		env  string
	}{
		{name: "sqlite", kind: common.DatabaseTypeSQLite},
		{name: "mysql", kind: common.DatabaseTypeMySQL, env: "TEST_MYSQL_DSN"},
		{name: "postgres", kind: common.DatabaseTypePostgreSQL, env: "TEST_POSTGRES_DSN"},
	}

	for _, database := range databases {
		t.Run(database.name, func(t *testing.T) {
			dsn := os.Getenv(database.env)
			if database.env != "" && strings.TrimSpace(dsn) == "" {
				t.Skipf("set %s to run the %s settlement test", database.env, database.name)
			}

			var dialector gorm.Dialector
			switch database.kind {
			case common.DatabaseTypeSQLite:
				dialector = sqlite.Open(":memory:")
			case common.DatabaseTypeMySQL:
				dialector = mysql.Open(dsn)
			case common.DatabaseTypePostgreSQL:
				dialector = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			default:
				t.Fatalf("unsupported test database: %s", database.kind)
			}

			prefix := "razorpay_" + strings.ReplaceAll(common.NewRequestId(), "-", "") + "_"
			db, err := gorm.Open(dialector, &gorm.Config{
				NamingStrategy: schema.NamingStrategy{TablePrefix: prefix},
			})
			require.NoError(t, err)

			previousDB, previousLogDB := DB, LOG_DB
			previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			previousRedisEnabled := common.RedisEnabled
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(database.kind, database.kind)
			common.RedisEnabled = false
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&Log{}, &TopUp{}, &User{}))
				sqlDB, err := db.DB()
				require.NoError(t, err)
				require.NoError(t, sqlDB.Close())
				DB, LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(previousMainType, previousLogType)
				common.RedisEnabled = previousRedisEnabled
			})

			require.NoError(t, db.AutoMigrate(&User{}, &TopUp{}, &Log{}))
			sqlDB, err := db.DB()
			require.NoError(t, err)
			if database.kind == common.DatabaseTypeSQLite {
				sqlDB.SetMaxOpenConns(1)
			}

			user := &User{Username: "razorpay_settlement_test", Status: common.UserStatusEnabled, Quota: 7}
			require.NoError(t, db.Create(user).Error)
			orderID := "order_" + strings.ReplaceAll(common.NewRequestId(), "-", "")
			topUp := &TopUp{
				UserId:          user.Id,
				Amount:          1,
				Money:           2,
				TradeNo:         orderID,
				PaymentMethod:   PaymentMethodRazorpay,
				PaymentProvider: PaymentProviderRazorpay,
				CreateTime:      common.GetTimestamp(),
				Status:          common.TopUpStatusPending,
			}
			require.NoError(t, db.Create(topUp).Error)

			proof := RazorpayPaymentProof{
				PaymentID:   "pay_" + strings.ReplaceAll(common.NewRequestId(), "-", ""),
				OrderID:     orderID,
				AmountPaise: 200,
				Currency:    "INR",
				Status:      "captured",
				Captured:    true,
			}
			type settlementResult struct {
				alreadyDone bool
				err         error
			}
			results := make(chan settlementResult, 2)
			start := make(chan struct{})
			var waitGroup sync.WaitGroup
			for range 2 {
				waitGroup.Go(func() {
					<-start
					alreadyDone, err := SettleRazorpayTopUp(orderID, proof, "127.0.0.1")
					results <- settlementResult{alreadyDone: alreadyDone, err: err}
				})
			}
			close(start)
			waitGroup.Wait()
			close(results)

			alreadyDoneCount := 0
			for result := range results {
				require.NoError(t, result.err)
				if result.alreadyDone {
					alreadyDoneCount++
				}
			}
			assert.Equal(t, 1, alreadyDoneCount)

			var settledUser User
			require.NoError(t, db.Select("quota").Where("id = ?", user.Id).First(&settledUser).Error)
			assert.Equal(t, 8, settledUser.Quota)
			require.NoError(t, db.Select("status").Where("trade_no = ?", orderID).First(topUp).Error)
			assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)

			fullWalletUser := &User{
				Username: "razorpay_rollback_test",
				AffCode:  "razorpay_rollback",
				Status:   common.UserStatusEnabled,
				Quota:    common.MaxWalletQuota,
			}
			require.NoError(t, db.Create(fullWalletUser).Error)
			rollbackOrderID := fmt.Sprintf("order_rollback_%d", fullWalletUser.Id)
			rollbackTopUp := &TopUp{
				UserId:          fullWalletUser.Id,
				Amount:          1,
				Money:           2,
				TradeNo:         rollbackOrderID,
				PaymentMethod:   PaymentMethodRazorpay,
				PaymentProvider: PaymentProviderRazorpay,
				CreateTime:      common.GetTimestamp(),
				Status:          common.TopUpStatusPending,
			}
			require.NoError(t, db.Create(rollbackTopUp).Error)
			rollbackProof := proof
			rollbackProof.OrderID = rollbackOrderID
			rollbackProof.PaymentID = "pay_rollback_" + fmt.Sprint(fullWalletUser.Id)
			_, err = SettleRazorpayTopUp(rollbackOrderID, rollbackProof, "127.0.0.1")
			require.Error(t, err)
			require.NoError(t, db.Select("status").Where("trade_no = ?", rollbackOrderID).First(rollbackTopUp).Error)
			assert.Equal(t, common.TopUpStatusPending, rollbackTopUp.Status)
			require.NoError(t, db.Select("quota").Where("id = ?", fullWalletUser.Id).First(fullWalletUser).Error)
			assert.Equal(t, common.MaxWalletQuota, fullWalletUser.Quota)
		})
	}
}
