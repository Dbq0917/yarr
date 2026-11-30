package tests

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

func dbtest(t *testing.T, testcase func(t *testing.T, db storage.Storage)) {
	t.Parallel()
	testurls := map[string]string{
		"sqlite": ":memory:",
	}

	if pgImage := os.Getenv("YARR_POSTGRES_TEST_IMAGE"); pgImage != "" {
		dburl, cleanup := startPostgresContainer(t, pgImage)
		t.Cleanup(cleanup)
		testurls["postgres"] = dburl
	} else if !testing.Short() {
		t.Fatalf("YARR_POSTGRES_TEST_IMAGE not set; use -short to skip docker tests")
	}

	for testname, url := range testurls {
		db, err := storage.New(url)
		if err != nil {
			t.Fatalf("failed to init storage for %s: %v", url, err)
		}
		t.Run(testname, func(t *testing.T) {
			testcase(t, db)
		})
	}
}

func TestStartupRepairsDanglingFeedFolders(t *testing.T) {
	t.Parallel()

	t.Run("sqlite", func(t *testing.T) {
		url := filepath.Join(t.TempDir(), "test.db")
		testDanglingFeedFolder(t, url, url+"?_foreign_keys=off", "sqlite3_yarr",
			func(rawdb *sql.DB, feedID, folderID int64) error {
				if _, err := rawdb.Exec(`delete from folders where id = ?`, folderID); err != nil {
					return err
				}
				var got *int64
				if err := rawdb.QueryRow(`select folder_id from feeds where id = ?`, feedID).Scan(&got); err != nil {
					return err
				}
				if got == nil {
					return fmt.Errorf("expected a dangling folder id")
				}
				return nil
			})
	})

	if pgImage := os.Getenv("YARR_POSTGRES_TEST_IMAGE"); pgImage != "" {
		t.Run("postgres", func(t *testing.T) {
			dburl, cleanup := startPostgresContainer(t, pgImage)
			t.Cleanup(cleanup)
			testDanglingFeedFolder(t, dburl, dburl, "postgres",
				func(rawdb *sql.DB, feedID, folderID int64) error {
					if _, err := rawdb.Exec(`alter table feeds drop constraint if exists feeds_folder_id_fkey`); err != nil {
						return err
					}
					if _, err := rawdb.Exec(`delete from folders where id = $1`, folderID); err != nil {
						return err
					}
					var got *int64
					if err := rawdb.QueryRow(`select folder_id from feeds where id = $1`, feedID).Scan(&got); err != nil {
						return err
					}
					if got == nil {
						return fmt.Errorf("expected a dangling folder id")
					}
					return nil
				})
		})
	}
}

func testDanglingFeedFolder(
	t *testing.T,
	url,
	rawURL,
	driver string,
	makeDangling func(*sql.DB, int64, int64) error,
) {
	t.Helper()

	db, err := storage.New(url)
	if err != nil {
		t.Fatalf("failed to init storage: %v", err)
	}

	folder := db.CreateFolder("test")
	feed := db.CreateFeed(model.CreateFeedParams{
		Title:    "feed",
		FeedLink: "http://test.com/feed.xml",
		FolderID: &folder.Id,
	})
	if feed == nil {
		t.Fatal("expected feed")
	}
	if !db.CreateItems([]model.Item{{
		GUID:   "item",
		FeedId: feed.Id,
		Title:  "item",
		Date:   time.Now(),
	}}) {
		t.Fatal("failed to create item")
	}

	if err := db.Close(); err != nil {
		t.Fatalf("failed to close storage: %v", err)
	}

	rawdb, err := sql.Open(driver, rawURL)
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	if err := makeDangling(rawdb, feed.Id, folder.Id); err != nil {
		rawdb.Close()
		t.Fatalf("failed to leave feed folder dangling: %v", err)
	}
	if err := rawdb.Close(); err != nil {
		t.Fatalf("failed to close database: %v", err)
	}

	db, err = storage.New(url)
	if err != nil {
		t.Fatalf("failed to reopen storage: %v", err)
	}
	defer db.Close()

	repaired := db.GetFeed(feed.Id)
	if repaired == nil {
		t.Fatal("feed was deleted while repairing its folder")
	}
	if repaired.FolderId != nil {
		t.Errorf("expected dangling feed to move to the top level, got folder %d", *repaired.FolderId)
	}
	items := db.ListItems(model.ItemFilter{FeedID: &feed.Id}, 10, false, false)
	if len(items) != 1 {
		t.Errorf("expected item to survive repair, got %d items", len(items))
	}
}

func startPostgresContainer(t *testing.T, image string) (string, func()) {
	// database credentials
	dbUser := "testuser"
	dbPass := "password"
	dbName := "yarrtest"

	// generate unique container name
	testHash := sha256.Sum256([]byte(t.Name()))
	containerName := fmt.Sprintf("yarr-test-pg-%x-%d", testHash[:8], time.Now().UnixNano())

	cmd := exec.Command(
		"docker", "run", "-d", "--rm",
		"--name", containerName,
		"-p", "0:5432",
		"-e", "POSTGRES_USER="+dbUser,
		"-e", "POSTGRES_PASSWORD="+dbPass,
		"-e", "POSTGRES_DB="+dbName,
		image,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to start postgres container: %v\n%s", err, string(out))
	}

	// retrieve the host port assigned by docker
	portCmd := exec.Command("docker", "port", containerName, "5432/tcp")
	portOut, err := portCmd.Output()
	if err != nil {
		t.Fatalf("failed to get container port: %v", err)
	}
	parts := strings.Split(strings.TrimSpace(string(portOut)), ":")
	dbPort := parts[len(parts)-1]

	// build connection string
	pgUrl := fmt.Sprintf(
		"postgres://%s:%s@localhost:%s/%s?sslmode=disable",
		dbUser,
		dbPass,
		dbPort,
		dbName,
	)

	// wait up to 15 seconds for the container to accept connections
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		db, err := sql.Open("postgres", pgUrl)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err = db.PingContext(ctx)
		cancel()
		db.Close()
		if err == nil {
			goto ready
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for postgres container to be ready")

ready:
	// return connection url and a cleanup function that stops the container
	return pgUrl, func() {
		stop := exec.Command("docker", "stop", containerName)
		if err := stop.Run(); err != nil {
			t.Logf("failed to stop container %s: %v", containerName, err)
		}
	}
}
