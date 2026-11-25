package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/msjurset/gostash/internal/model"
	"github.com/msjurset/gostash/internal/tui"
	"github.com/spf13/cobra"
)

var cookCmd = &cobra.Command{
	Use:   "cook <id>",
	Short: "Launch the interactive Cooking Assistant Wizard for a recipe item",
	Long: `Open the full-screen Cooking Assistant Wizard for a stashed recipe item.
Features a pinned canonical ingredients checklist with active-step culinary
highlighting, step-by-step instruction cards, and spoken step narration.`,
	Args:         cobra.ExactArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		defer s.Close()

		ctx := context.Background()
		item, err := s.GetItem(ctx, args[0])
		if err != nil {
			return err
		}

		var archivePath string
		if item.StorePath != "" {
			fs := openFileStore()
			archivePath = fs.Path(item.StorePath)
		}

		hadSavedRecipe := item.Recipe() != nil
		rec := model.ExtractOrLoadRecipe(item, archivePath)
		if rec == nil || (len(rec.Ingredients) == 0 && len(rec.Instructions) == 0) {
			return fmt.Errorf("no structured recipe found on %q (%s)", item.Title, shortID(item.ID))
		}

		// Persist newly extracted recipe metadata back to the store so
		// subsequent previews and syncs have it ready.
		if !hadSavedRecipe {
			var meta map[string]any
			if len(item.Metadata) > 0 {
				_ = json.Unmarshal(item.Metadata, &meta)
			}
			if meta == nil {
				meta = make(map[string]any)
			}
			meta["recipe"] = rec
			if raw, err := json.Marshal(meta); err == nil {
				item.Metadata = raw
				_ = s.UpdateItem(ctx, item)
			}
		}

		return tui.RunCookingWizard(s, item, rec)
	},
}

func init() {
	rootCmd.AddCommand(cookCmd)
}
