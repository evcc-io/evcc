package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/evcc-io/evcc/util"
	"github.com/libtnb/sqlite"
	"github.com/mitchellh/go-homedir"
	"gorm.io/gorm"
	sqlite3 "modernc.org/sqlite"
	sqlite3lib "modernc.org/sqlite/lib"
)

var (
	Instance *gorm.DB
	filePath string // Store the actual SQLite file path
)

func FilePath() string {
	return filePath
}

func New(driver, dsn string) (*gorm.DB, error) {
	var dialect gorm.Dialector
	var memory bool

	switch driver {
	case "sqlite":
		// Split database path and connection parameters
		dbPath, params, _ := strings.Cut(dsn, "?")

		file, err := homedir.Expand(dbPath)
		if err != nil {
			return nil, err
		}

		memory = file == ":memory:" || strings.Contains(params, "mode=memory")

		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return nil, err
		}

		// Store the expanded file path for later use
		filePath = file

		// WAL with synchronous NORMAL syncs to disk on checkpoint instead of every commit,
		// a power loss may drop the latest commits but cannot corrupt the database.
		// It creates evcc.db-wal and evcc.db-shm next to the database.
		// A 16 MB page cache per connection (default 2 MB) speeds up long history reads.
		for _, pragma := range []string{"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(1)", "auto_vacuum(INCREMENTAL)", "cache_size(-16384)"} {
			// add pragma if not already present
			if short, _, _ := strings.Cut(pragma, "("); strings.Contains(params, "_pragma="+short) {
				continue
			}

			// append '&' if there are existing connection parameters
			if len(params) > 0 {
				params += "&"
			}

			params += "_pragma=" + pragma
		}

		// take the write lock on BEGIN, so concurrent writers wait on busy_timeout
		// instead of failing with SQLITE_BUSY when upgrading from a read
		if !strings.Contains(params, "_txlock=") {
			params += "&_txlock=immediate"
		}

		connectionStr := file + "?" + params

		util.NewLogger("main").INFO.Println("using sqlite database:", connectionStr)

		dialect = sqlite.Open(connectionStr)
	// case "postgres":
	// 	dialect = postgres.Open(dsn)
	// case "mysql":
	// 	dialect = mysql.Open(dsn)
	default:
		return nil, fmt.Errorf("invalid database type: %s not in [sqlite]", driver)
	}

	db, err := gorm.Open(dialect, &gorm.Config{
		Logger: &Logger{util.NewLogger("db")},
	})
	if err != nil {
		return nil, err
	}

	// WAL lets readers run alongside the single writer. In-memory databases
	// exist per connection and need exactly one.
	if sqlDB, err := db.DB(); err == nil && memory {
		sqlDB.SetMaxOpenConns(1)
	}

	return db, nil
}

func NewInstance(driver, dsn string) error {
	db, err := New(strings.ToLower(driver), dsn)
	if err != nil {
		return err
	}

	Instance = db

	mu.Lock()
	defer mu.Unlock()

	for _, f := range registry {
		if err := f(db); err != nil {
			return err
		}
	}

	return nil
}

func Close() error {
	db, err := Instance.DB()
	if err != nil {
		return err
	}
	return db.Close()
}

// IsReadonly reports whether err indicates a database file that is not
// writable by the current user. The code mask covers extended result codes.
func IsReadonly(err error) bool {
	var serr *sqlite3.Error
	return errors.As(err, &serr) && serr.Code()&0xff == sqlite3lib.SQLITE_READONLY
}

type backuper interface {
	NewBackup(string) (*sqlite3.Backup, error)
	NewRestore(string) (*sqlite3.Backup, error)
}

// backupStepPages is the number of pages copied per backup step, 16 MB with the default page size
const backupStepPages = 4096

func runWithBackuper(ctx context.Context, fun func(backuper) (*sqlite3.Backup, error)) error {
	live, err := Instance.DB()
	if err != nil {
		return err
	}

	conn, err := live.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	return conn.Raw(func(driverConn any) error {
		conn, ok := driverConn.(backuper)
		if !ok {
			return errors.New("invalid db type")
		}

		bck, err := fun(conn)
		if err != nil {
			return err
		}

		// copy in chunks so that a timeout or cancellation stops the copy
		for more := true; more; {
			if err := ctx.Err(); err != nil {
				return errors.Join(err, bck.Finish())
			}

			if more, err = bck.Step(backupStepPages); err != nil {
				return errors.Join(err, bck.Finish())
			}
		}

		return bck.Finish()
	})
}

func Backup(ctx context.Context, target string) error {
	return runWithBackuper(ctx, func(conn backuper) (*sqlite3.Backup, error) {
		return conn.NewBackup(target)
	})
}

func Restore(ctx context.Context, target string) error {
	// a restore is never interrupted halfway
	return runWithBackuper(context.WithoutCancel(ctx), func(conn backuper) (*sqlite3.Backup, error) {
		return conn.NewRestore(target)
	})
}
