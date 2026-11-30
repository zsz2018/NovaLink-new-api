package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

// This maintenance command requires deployment-shell and primary DB access.
// Release is an offline operation because an uncommitted upstream request may
// have no durable task association to check. There is no HTTP mutation route.
func runWalletHolds(args []string) error {
	if len(args) == 0 || args[0] != "list" && args[0] != "release" {
		return errors.New("usage: new-api wallet-holds list [-after ID] [-limit N] | release -help")
	}
	flags := flag.NewFlagSet("wallet-holds "+args[0], flag.ContinueOnError)
	var release model.WalletHoldRelease
	var after int64
	var limit int
	if args[0] == "list" {
		flags.Int64Var(&after, "after", 0, "show held operations after this row ID")
		flags.IntVar(&limit, "limit", 50, "maximum rows to return (1 to 100)")
	} else {
		flags.Int64Var(&release.ID, "id", 0, "observed wallet operation row ID")
		flags.IntVar(&release.UserID, "user", 0, "observed wallet user ID")
		flags.StringVar(&release.OperationKey, "key", "", "observed wallet operation key")
		flags.IntVar(&release.Quota, "quota", -1, "observed held quota")
		flags.Int64Var(&release.Version, "version", -1, "observed operation version")
		flags.StringVar(&release.Operator, "operator", "", "deployment operator identity")
		flags.StringVar(&release.Evidence, "evidence", "", "non-secret evidence or incident reference for the no-charge decision")
		flags.BoolVar(&release.ConfirmedWritersStopped, "confirm-no-charge-and-writers-stopped", false, "confirm no wallet charge is owed and every wallet writer on this database has stopped")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected wallet-holds command arguments")
	}
	gin.DefaultWriter = os.Stderr
	_ = godotenv.Load(".env")
	common.InitEnv()
	if err := model.InitWalletHoldMaintenance(); err != nil {
		return err
	}
	sqlDB, err := model.DB.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if args[0] == "list" {
		held, err := model.ListHeldWalletOperations(ctx, after, limit)
		if err != nil {
			return err
		}
		data, err := common.Marshal(held)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, string(data))
		return err
	}
	if err := common.InitRedisClient(); err != nil {
		return err
	}
	if err := model.ReleaseWalletHold(ctx, release); err != nil {
		return err
	}
	_, err = fmt.Fprintf(os.Stdout, "Wallet hold %d released or already released by the same decision\n", release.ID)
	return err
}
