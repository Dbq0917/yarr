package worker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nkanaev/yarr/src/client"
	"github.com/nkanaev/yarr/src/server"
	"github.com/nkanaev/yarr/src/storage/model"
)

const feedFixture = `<?xml version="1.0"?>
	<rss version="2.0">
		<channel>
			<title>RSS Title</title>
			<link>http://example.com</link>
			<item>
				<title>Item 1</title>
				<link>http://example.com/1</link>
			</item>
		</channel>
	</rss>`

func TestAddFeedTitle(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override string
		want     string
	}{
		{name: "rss title", want: "RSS Title"},
		{name: "override", override: "Override Title", want: "Override Title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/rss+xml")
				w.Write([]byte(feedFixture))
			}))
			defer feedSrv.Close()

			w := NewWorker(db, client.NewBuilder().Build())
			result, err := w.AddFeed(context.Background(), db, server.FeedLink{
				URL:   feedSrv.URL,
				Title: tc.override,
			})
			if err != nil {
				t.Fatal(err)
			}
			if result.Feed == nil {
				t.Fatal("expected a feed, got nil")
			}
			if result.Feed.Title != tc.want {
				t.Errorf("title = %q; want %q", result.Feed.Title, tc.want)
			}
			if items := db.CountItems(); items != 1 {
				t.Errorf("stored items = %d; want 1", items)
			}
		})
	}
}

func TestAddFeedChoices(t *testing.T) {
	db := newTestDB(t)
	pageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head>
			<link rel="alternate" type="application/rss+xml" title="First" href="http://example.com/one.xml">
			<link rel="alternate" type="application/atom+xml" title="Second" href="http://example.com/two.xml">
		</head></html>`))
	}))
	defer pageSrv.Close()

	w := NewWorker(db, client.NewBuilder().Build())
	result, err := w.AddFeed(context.Background(), db, server.FeedLink{URL: pageSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if result.Feed != nil {
		t.Errorf("expected no feed, got %+v", result.Feed)
	}
	if len(result.Choices) != 2 {
		t.Fatalf("choices = %d; want 2", len(result.Choices))
	}
}

func TestAddOPML(t *testing.T) {
	const doc = `<?xml version="1.0" encoding="UTF-8"?>
	<opml version="1.1">
	<body>
		<outline type="rss" text="top feed" xmlUrl="https://example.com/top.xml"/>
		<outline type="rss" text="no url"/>
		<outline text="design">
			<outline type="rss" text="top feed" xmlUrl="https://example.com/top.xml"/>
			<outline type="rss" title="title only" xmlUrl="https://example.com/design.xml"/>
		</outline>
		<outline text="empty">
			<outline type="rss" text="also no url"/>
		</outline>
	</body>
	</opml>`

	t.Run("dedupe first occurrence and skip empty folders", func(t *testing.T) {
		db := newTestDB(t)
		w := NewWorker(db, client.NewBuilder().Build())

		if err := w.AddOPML(context.Background(), db, strings.NewReader(doc)); err != nil {
			t.Fatal(err)
		}

		feeds := db.ListFeeds()
		if len(feeds) != 2 {
			t.Fatalf("feeds = %d; want 2: %#v", len(feeds), feeds)
		}
		folders := db.ListFolders()
		if len(folders) != 1 || folders[0].Title != "design" {
			t.Fatalf("folders = %#v; want only design", folders)
		}

		byLink := make(map[string]model.Feed, len(feeds))
		for _, feed := range feeds {
			byLink[feed.FeedLink] = feed
		}
		top := byLink["https://example.com/top.xml"]
		if top.FolderId != nil {
			t.Errorf("top feed moved into folder %d; want it to stay top-level", *top.FolderId)
		}
		design := byLink["https://example.com/design.xml"]
		if design.FolderId == nil || *design.FolderId != folders[0].Id {
			t.Errorf("design feed folder = %v; want %d", design.FolderId, folders[0].Id)
		}
		if design.Title != "title only" {
			t.Errorf("design feed title = %q; want title attribute fallback", design.Title)
		}
	})

	t.Run("existing feeds keep their folder", func(t *testing.T) {
		db := newTestDB(t)
		existing := db.CreateFeed(model.CreateFeedParams{
			Title:    "existing",
			FeedLink: "https://example.com/top.xml",
		})
		w := NewWorker(db, client.NewBuilder().Build())

		if err := w.AddOPML(context.Background(), db, strings.NewReader(doc)); err != nil {
			t.Fatal(err)
		}

		after := db.GetFeed(existing.Id)
		if after == nil {
			t.Fatal("existing feed disappeared")
		}
		if after.FolderId != nil {
			t.Errorf("existing feed moved into folder %d; want top-level", *after.FolderId)
		}
	})
}
