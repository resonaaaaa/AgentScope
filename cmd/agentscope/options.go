package main

import (
	"context"

	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
	mysqlstorage "github.com/resonaaaaa/AgentScope/storage/mysql"
)

const dsnKey = "AGENTSCOPE_MYSQL_DSN"

func credentials() []string {
	keys := []string{"DEEPSEEK_API_KEY", dsnKey, "AGENTSCOPE_MYSQL_TEST_DSN", "MYSQL_PASSWORD", "MYSQL_ROOT_PASSWORD", "DATABASE_URL"}
	dotenv, _ := godotenv.Read(".env")
	var values []string
	for _, key := range keys {
		for _, value := range []string{os.Getenv(key), dotenv[key]} {
			if value == "" {
				continue
			}
			values = append(values, value)
			if key == dsnKey || key == "AGENTSCOPE_MYSQL_TEST_DSN" {
				if config, err := mysqldriver.ParseDSN(value); err == nil && config.Passwd != "" {
					values = append(values, config.Passwd)
				}
			}
		}
	}
	return values
}

func connect(ctx context.Context) (*mysqlstorage.Store, func(), error) {
	dsn, ok := os.LookupEnv(dsnKey)
	if !ok {
		values, err := godotenv.Read(".env")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, badArgs("cannot read .env configuration")
		}
		dsn = values[dsnKey]
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, nil, badArgs(dsnKey + " is required for MySQL commands")
	}
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil || config.DBName == "" {
		return nil, nil, badArgs("invalid " + dsnKey)
	}
	if config.Timeout == 0 {
		config.Timeout = 5 * time.Second
	}
	if config.ReadTimeout == 0 {
		config.ReadTimeout = 10 * time.Second
	}
	if config.WriteTimeout == 0 {
		config.WriteTimeout = 10 * time.Second
	}
	store, err := mysqlstorage.Open(ctx, config.FormatDSN())
	if err != nil {
		return nil, nil, err
	}
	return store, func() { store.Close() }, nil
}
func flagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseFlags lets options follow the explicit source and path or run ID.
func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	var options, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		key, _, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		f := fs.Lookup(key)
		if f == nil {
			return nil, badArgs("unknown " + fs.Name() + " option")
		}
		options = append(options, arg)
		if f, ok := f.Value.(interface{ IsBoolFlag() bool }); !assigned && (!ok || !f.IsBoolFlag()) {
			if i+1 == len(args) {
				return nil, badArgs("missing value for " + key)
			}
			i++
			options = append(options, args[i])
		}
	}
	if err := fs.Parse(options); err != nil {
		return nil, badArgs("invalid " + fs.Name() + " option value")
	}
	return positional, nil
}
