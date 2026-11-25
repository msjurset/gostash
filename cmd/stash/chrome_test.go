package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/msjurset/gostash/internal/filestore"
	"github.com/msjurset/gostash/internal/store"
)

func TestChromeNativeHostRecipeMetadata(t *testing.T) {
	db, err := store.NewSQLite(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	fs := filestore.New(t.TempDir())
	ctx := context.Background()

	recipePayload := map[string]any{
		"title":    "Thai Turkey Lettuce Wraps",
		"prepTime": "15 mins",
		"ingredients": []map[string]any{
			{"text": "1/4 cup creamy peanut butter"},
			{"text": "2 tablespoons soy sauce"},
		},
		"instructions": []map[string]any{
			{"stepNumber": 1, "text": "Mix up peanut sauce."},
		},
	}

	// 1. Stash snippet with recipe metadata
	stashResp := handleNativeRequest(ctx, db, fs, &nativeRequest{
		Action: "stash_text",
		Text:   "Thai Turkey Lettuce Wraps recipe notes",
		Title:  "Thai Turkey Lettuce Wraps",
		Tags:   []string{"recipe", "dinner"},
		Recipe: recipePayload,
	})
	if !stashResp.OK || stashResp.Item == nil {
		t.Fatalf("stash_text failed: %+v", stashResp)
	}

	// 2. Search and verify metadata.recipe is returned
	searchResp := handleNativeRequest(ctx, db, fs, &nativeRequest{
		Action: "search",
		Query:  "tag:recipe",
		Limit:  10,
	})
	if !searchResp.OK || len(searchResp.Items) != 1 {
		t.Fatalf("expected 1 search result, got %+v", searchResp)
	}

	var meta map[string]any
	if err := json.Unmarshal(searchResp.Items[0].Metadata, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	rMap, ok := meta["recipe"].(map[string]any)
	if !ok || rMap["title"] != "Thai Turkey Lettuce Wraps" {
		t.Fatalf("expected recipe title in search result metadata, got %+v", meta)
	}

	// 3. Update recipe via save_recipe action
	updatedRecipe := map[string]any{
		"title":    "Updated Thai Wraps",
		"prepTime": "20 mins",
	}
	updateResp := handleNativeRequest(ctx, db, fs, &nativeRequest{
		Action: "save_recipe",
		ItemID: stashResp.Item.ID,
		Recipe: updatedRecipe,
		Tags:   []string{"thai"},
	})
	if !updateResp.OK || updateResp.Item == nil {
		t.Fatalf("save_recipe failed: %+v", updateResp)
	}

	var updatedMeta map[string]any
	_ = json.Unmarshal(updateResp.Item.Metadata, &updatedMeta)
	uMap, ok := updatedMeta["recipe"].(map[string]any)
	if !ok || uMap["title"] != "Updated Thai Wraps" {
		t.Fatalf("expected updated recipe title, got %+v", updatedMeta)
	}
}

func TestChromeUpdateURLUpdatesTitle(t *testing.T) {
	db, err := store.NewSQLite(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	fs := filestore.New(t.TempDir())
	ctx := context.Background()

	stashResp := handleNativeRequest(ctx, db, fs, &nativeRequest{
		Action:    "stash_url",
		URL:       "https://example.invalid/custom-title-test",
		Title:     "Custom Initial Title",
		UserTitle: "Custom Initial Title",
	})
	if !stashResp.OK || stashResp.Item == nil {
		t.Fatalf("stash_url failed: %+v", stashResp)
	}
	if stashResp.Item.Title != "Custom Initial Title" {
		t.Fatalf("expected title %q, got %q", "Custom Initial Title", stashResp.Item.Title)
	}

	updateResp := handleNativeRequest(ctx, db, fs, &nativeRequest{
		Action: "update_url",
		URL:    "https://example.invalid/custom-title-test",
		Title:  "Renamed Title From Popup",
		Notes:  "Added note",
	})
	if !updateResp.OK || updateResp.Item == nil {
		t.Fatalf("update_url failed: %+v", updateResp)
	}
	if updateResp.Item.Title != "Renamed Title From Popup" {
		t.Fatalf("expected updated title %q, got %q", "Renamed Title From Popup", updateResp.Item.Title)
	}
}
