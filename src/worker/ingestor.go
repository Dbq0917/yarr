package worker

import (
	"context"
	"errors"
	"io"

	"github.com/nkanaev/yarr/src/parser/opml"
	"github.com/nkanaev/yarr/src/server"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

var (
	_ server.FeedScheduler = (*Worker)(nil)
	_ server.FeedIngestor  = (*Worker)(nil)
)

func (w *Worker) AddFeed(ctx context.Context, store storage.Storage, link server.FeedLink) (server.AddFeedResult, error) {
	result, err := DiscoverFeed(w.client, link.URL)
	if err != nil {
		return server.AddFeedResult{}, err
	}

	if len(result.Sources) > 0 {
		choices := make([]server.FeedLink, len(result.Sources))
		for i, source := range result.Sources {
			choices[i] = server.FeedLink{
				URL:           source.URL,
				Title:         source.Title,
			}
		}
		return server.AddFeedResult{Choices: choices}, nil
	}

	if result.Feed == nil {
		return server.AddFeedResult{}, errors.New("no feed found")
	}

	title := result.Feed.Title
	if link.Title != "" {
		title = link.Title
	}

	feed := store.CreateFeed(model.CreateFeedParams{
		Title:    title,
		Link:     result.Feed.SiteURL,
		FeedLink: result.FeedLink,
	})
	items := ConvertItems(result.Feed.Items, *feed)
	if len(items) > 0 {
		store.CreateItems(items)
	}
	if feed.Icon == nil {
		w.FindFeedFavicon(*feed)
	}
	return server.AddFeedResult{Feed: feed}, nil
}

func (w *Worker) AddOPML(ctx context.Context, store storage.Storage, file io.Reader) error {
	doc, err := opml.Parse(file)
	if err != nil {
		return err
	}

	seen := make(map[string]bool)
	importFeed := func(f opml.Feed, folderID *int64) {
		if f.FeedUrl == "" || seen[f.FeedUrl] {
			return
		}
		seen[f.FeedUrl] = true
		store.CreateFeed(model.CreateFeedParams{
			Title:    f.Title,
			Link:     f.SiteUrl,
			FeedLink: f.FeedUrl,
			FolderID: folderID,
		})
	}

	for _, f := range doc.Feeds {
		importFeed(f, nil)
	}
	for _, f := range doc.Folders {
		feeds := f.AllFeeds()
		pending := make([]opml.Feed, 0, len(feeds))
		for _, ff := range feeds {
			if ff.FeedUrl != "" && !seen[ff.FeedUrl] {
				pending = append(pending, ff)
			}
		}
		if len(pending) == 0 {
			continue
		}
		folder := store.CreateFolder(f.Title)
		for _, ff := range pending {
			importFeed(ff, &folder.Id)
		}
	}

	w.RefreshFeeds()
	return nil
}
