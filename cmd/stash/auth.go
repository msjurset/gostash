package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/msjurset/gostash/internal/config"
	"github.com/msjurset/gostash/internal/credentials"
	"github.com/spf13/cobra"
)

// `stash auth` — manages cached credentials. Today the only secret
// we cache is the Gemini API key (for the daemon's identify worker
// to call Google without prompting TouchID per call); future paid
// integrations would slot in alongside without restructuring.
//
// Storage shape: system keychain under service="stash". The running
// stash binary is in the keychain ACL so `stash serve` (launched by
// launchd, no GUI context) can read silently. Re-running set-* with
// a different op:// reference replaces the cached value AND
// refreshes the ACL — important when brew or a manual move puts the
// binary at a new path.
var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Manage cached credentials (1Password → system keychain)",
	Long: "Resolve secrets from 1Password and cache them in the system\n" +
		"keychain so background daemons (stash serve, identify worker)\n" +
		"can read them without GUI interaction.\n\n" +
		"Secrets live in 1Password; the keychain is a cache. Re-run\n" +
		"`set-*` any time to refresh.",
}

var authSetGeminiCmd = &cobra.Command{
	Use:   "set-gemini <op://reference>",
	Short: "Resolve a Gemini API key from 1Password and cache it",
	Long: "Reads a 1Password reference (e.g. op://Personal/Gemini/credential),\n" +
		"resolves it via `op read` (TouchID prompt happens here, in your\n" +
		"interactive shell), and stores the resolved key in the system\n" +
		"keychain. The launchd-spawned `stash serve` reads it from the\n" +
		"keychain — never from disk in plaintext.\n\n" +
		"Re-run with a new reference to rotate. Re-run with the same\n" +
		"reference to refresh after a key value change in 1Password.",
	Args: cobra.ExactArgs(1),
	RunE: runAuthSetGemini,
}

var authSetPaidGeminiCmd = &cobra.Command{
	Use:   "set-paid-gemini <op://reference>",
	Short: "Resolve a Paid-tier Gemini API key from 1Password and cache it",
	Long: "Reads a 1Password reference for the paid-tier Gemini API key\n" +
		"(e.g. op://Private/Stash Gemini API Key/password), resolves it via\n" +
		"`op read` (TouchID prompt happens here, in your interactive shell),\n" +
		"and stores the resolved key in the system keychain under\n" +
		"`gemini-paid-api-key`. The running binary is added to the Keychain ACL.\n\n" +
		"Also enables paid_tier_enabled in config.",
	Args: cobra.ExactArgs(1),
	RunE: runAuthSetPaidGemini,
}

var authShowGeminiCmd = &cobra.Command{
	Use:   "show-gemini",
	Short: "Show whether Gemini keys are cached (does not print the keys)",
	RunE:  runAuthShowGemini,
}

var (
	clearPaidOnly bool
	clearAllKeys  bool
)

var authClearGeminiCmd = &cobra.Command{
	Use:   "clear-gemini",
	Short: "Remove cached Gemini keys from the system keychain",
	RunE:  runAuthClearGemini,
}

var authRefreshGeminiCmd = &cobra.Command{
	Use:   "refresh-gemini",
	Short: "Re-resolve cached Gemini keys from their saved op:// references",
	Long: "Reads the 1Password references saved by prior `stash auth\n" +
		"set-gemini` and `stash auth set-paid-gemini` (or config.toml), re-runs\n" +
		"`op read` for each, and writes the fresh values back into the system\n" +
		"keychain. The point of refresh is that the deploy step can run this\n" +
		"with no arguments to re-prime the Keychain ACL for the newly-installed\n" +
		"binary — the user's only interaction is the single TouchID prompt that\n" +
		"`op read` raises.\n\n" +
		"Refreshes both the primary (free tier) key and paid failover key if configured.",
	RunE: runAuthRefreshGemini,
}

var (
	failoverDurationHours int
	flagApproveForever    bool
	flagApproveYear       bool
)

var authApproveFailoverCmd = &cobra.Command{
	Use:   "approve-failover <operation>",
	Short: "Approve paid-tier failover for an operation",
	Args:  cobra.ExactArgs(1),
	RunE:  runAuthApproveFailover,
}

var authRevokeFailoverCmd = &cobra.Command{
	Use:   "revoke-failover [operation]",
	Short: "Revoke active paid-tier failover approval",
	RunE:  runAuthRevokeFailover,
}

var authCheckFailoverCmd = &cobra.Command{
	Use:   "check-failover [operation]",
	Short: "Check if paid-tier failover is approved for an operation (default: identify)",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runAuthCheckFailover,
}

func init() {
	authCmd.AddCommand(authSetGeminiCmd)
	authCmd.AddCommand(authSetPaidGeminiCmd)
	authCmd.AddCommand(authShowGeminiCmd)
	authClearGeminiCmd.Flags().BoolVar(&clearPaidOnly, "paid", false, "Clear only the paid-tier key")
	authClearGeminiCmd.Flags().BoolVar(&clearAllKeys, "all", false, "Clear both primary and paid-tier keys")
	authCmd.AddCommand(authClearGeminiCmd)
	authCmd.AddCommand(authRefreshGeminiCmd)

	authApproveFailoverCmd.Flags().IntVarP(&failoverDurationHours, "duration", "d", 24, "Approval duration in hours")
	authApproveFailoverCmd.Flags().BoolVar(&flagApproveYear, "year", false, "Approve for 1 year (8760 hours)")
	authApproveFailoverCmd.Flags().BoolVar(&flagApproveForever, "forever", false, "Approve indefinitely")
	authCmd.AddCommand(authApproveFailoverCmd)
	authCmd.AddCommand(authRevokeFailoverCmd)
	authCmd.AddCommand(authCheckFailoverCmd)
	rootCmd.AddCommand(authCmd)
}

func runAuthSetGemini(cmd *cobra.Command, args []string) error {
	ref := strings.TrimSpace(args[0])
	if !strings.HasPrefix(strings.ToLower(ref), "op://") {
		return fmt.Errorf("expected an op:// reference, got %q", ref)
	}
	val, err := credentials.ResolveAndCache(credentials.KeyGeminiAPIKey, ref)
	if err != nil {
		return err
	}
	// Persist the reference (not the secret) so `refresh-gemini`
	// can re-resolve without arguments. The deploy hook calls
	// refresh on every install, which would otherwise require
	// remembering and re-typing the op:// path each time.
	cfg := config.Get()
	cfg.GeminiOpRef = ref
	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("saving config: %w", err)
	}
	config.Reload()

	// Confirmation without echoing the secret. Length + tail is
	// enough to verify the user got the right item out of 1Password
	// (catches the classic "I had two keys named Gemini" mistake).
	tail := ""
	if len(val) >= 4 {
		tail = val[len(val)-4:]
	}
	fmt.Printf("Cached Gemini API key in keychain (length=%d, ends …%s).\n", len(val), tail)
	fmt.Printf("Reference saved to config: %s\n", ref)
	fmt.Println("`stash serve` will pick this up on its next identify cycle.")
	fmt.Println("Future `stash auth refresh-gemini` will re-resolve this reference.")
	return nil
}

func runAuthSetPaidGemini(cmd *cobra.Command, args []string) error {
	ref := strings.TrimSpace(args[0])
	if !strings.HasPrefix(strings.ToLower(ref), "op://") {
		return fmt.Errorf("expected an op:// reference, got %q", ref)
	}
	val, err := credentials.ResolveAndCache(credentials.KeyGeminiPaidAPIKey, ref)
	if err != nil {
		return err
	}
	cfg := config.Get()
	cfg.PaidCredential = ref
	cfg.PaidTierEnabled = true
	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("saving config: %w", err)
	}
	config.Reload()

	tail := ""
	if len(val) >= 4 {
		tail = val[len(val)-4:]
	}
	fmt.Printf("Cached Paid-tier Gemini API key in keychain (length=%d, ends …%s).\n", len(val), tail)
	fmt.Printf("Reference saved to config: %s\n", ref)
	fmt.Println("`stash serve` will pick this up for failover when free tier quota is hit.")
	fmt.Println("Future `stash auth refresh-gemini` will re-resolve this reference.")
	return nil
}

func runAuthRefreshGemini(cmd *cobra.Command, args []string) error {
	cfg := config.Get()
	ref := strings.TrimSpace(cfg.GeminiOpRef)
	paidRef := strings.TrimSpace(cfg.PaidCredential)

	if ref == "" && (paidRef == "" || !credentials.IsOpRef(paidRef)) {
		return errors.New("no Gemini op:// reference saved yet — run `stash auth set-gemini op://…` first")
	}

	var refreshedCount int
	if ref != "" {
		val, err := credentials.ResolveAndCache(credentials.KeyGeminiAPIKey, ref)
		if err != nil {
			return fmt.Errorf("refresh primary key (%s): %w", ref, err)
		}
		tail := ""
		if len(val) >= 4 {
			tail = val[len(val)-4:]
		}
		fmt.Printf("Refreshed primary Gemini key (length=%d, ends …%s) from %s.\n", len(val), tail, ref)
		refreshedCount++
	}

	if paidRef != "" && credentials.IsOpRef(paidRef) {
		val, err := credentials.ResolveAndCache(credentials.KeyGeminiPaidAPIKey, paidRef)
		if err != nil {
			return fmt.Errorf("refresh paid key (%s): %w", paidRef, err)
		}
		tail := ""
		if len(val) >= 4 {
			tail = val[len(val)-4:]
		}
		fmt.Printf("Refreshed paid Gemini key (length=%d, ends …%s) from %s.\n", len(val), tail, paidRef)
		refreshedCount++
	}
	return nil
}

func runAuthShowGemini(cmd *cobra.Command, args []string) error {
	val, err := credentials.Load(credentials.KeyGeminiAPIKey)
	if err != nil {
		fmt.Printf("Primary Gemini key: error loading from keychain: %v\n", err)
	} else if val == "" {
		fmt.Println("Primary Gemini key: not cached in keychain. (Run: stash auth set-gemini op://…)")
	} else {
		tail := ""
		if len(val) >= 4 {
			tail = val[len(val)-4:]
		}
		fmt.Printf("Primary Gemini key: cached (length=%d, ends …%s).\n", len(val), tail)
	}

	paidVal, err := credentials.Load(credentials.KeyGeminiPaidAPIKey)
	if err != nil {
		fmt.Printf("Paid Gemini key: error loading from keychain: %v\n", err)
	} else if paidVal == "" {
		fmt.Println("Paid Gemini key: not cached in keychain.")
	} else {
		tail := ""
		if len(paidVal) >= 4 {
			tail = paidVal[len(paidVal)-4:]
		}
		fmt.Printf("Paid Gemini key: cached (length=%d, ends …%s).\n", len(paidVal), tail)
	}

	cfg := config.Get()
	policy := cfg.FailoverPolicy
	if policy == "" {
		policy = "prompt"
	}
	fmt.Printf("Failover policy: %s (paid_tier_enabled=%v)\n", policy, cfg.PaidTierEnabled)

	st, err := openStore()
	if err == nil {
		defer st.Close()
		approved, _ := st.IsFailoverApproved(context.Background(), "identify")
		if approved {
			fmt.Println("Failover status ('identify'): APPROVED")
		} else {
			fmt.Println("Failover status ('identify'): unapproved (or expired)")
		}
	}
	return nil
}

func runAuthClearGemini(cmd *cobra.Command, args []string) error {
	if clearPaidOnly {
		if err := credentials.Delete(credentials.KeyGeminiPaidAPIKey); err != nil {
			return err
		}
		fmt.Println("Cleared cached Paid Gemini API key from keychain.")
		return nil
	}
	if clearAllKeys {
		_ = credentials.Delete(credentials.KeyGeminiPaidAPIKey)
		if err := credentials.Delete(credentials.KeyGeminiAPIKey); err != nil {
			return err
		}
		fmt.Println("Cleared all cached Gemini API keys from keychain.")
		return nil
	}
	if err := credentials.Delete(credentials.KeyGeminiAPIKey); err != nil {
		return err
	}
	fmt.Println("Cleared cached primary Gemini API key from keychain.")
	return nil
}

func runAuthApproveFailover(cmd *cobra.Command, args []string) error {
	op := strings.TrimSpace(args[0])
	var expires time.Time
	var dur int

	if flagApproveForever {
		expires = time.Date(2099, 12, 31, 23, 59, 59, 0, time.UTC)
		dur = 876000
	} else if flagApproveYear {
		expires = time.Now().UTC().Add(365 * 24 * time.Hour)
		dur = 8760
	} else {
		dur = failoverDurationHours
		if dur <= 0 {
			dur = config.Get().PaidApprovalDurationHours
			if dur <= 0 {
				dur = 24
			}
		}
		expires = time.Now().UTC().Add(time.Duration(dur) * time.Hour)
	}
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()

	if err := st.ApproveFailover(context.Background(), op, expires); err != nil {
		return err
	}

	if flagJSON {
		res := map[string]any{
			"approved":   true,
			"operation":  op,
			"expires_at": expires.Format(time.RFC3339),
			"duration":   dur,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}

	if flagApproveForever {
		fmt.Printf("Approved paid failover for %q indefinitely.\n", op)
	} else if flagApproveYear {
		fmt.Printf("Approved paid failover for %q for 1 year (until %s).\n", op, expires.Format("2006-01-02 15:04:05 MST"))
	} else {
		fmt.Printf("Approved paid failover for %q for %d hours (until %s).\n", op, dur, expires.Format("15:04:05 MST"))
	}
	return nil
}

func runAuthRevokeFailover(cmd *cobra.Command, args []string) error {
	op := ""
	if len(args) > 0 {
		op = strings.TrimSpace(args[0])
	}
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()

	if err := st.RevokeFailover(context.Background(), op); err != nil {
		return err
	}

	if flagJSON {
		res := map[string]any{
			"revoked":   true,
			"operation": op,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}

	if op == "" || op == "all" {
		fmt.Println("Revoked all active paid failover approvals.")
	} else {
		fmt.Printf("Revoked paid failover approval for %q.\n", op)
	}
	return nil
}

func runAuthCheckFailover(cmd *cobra.Command, args []string) error {
	op := "identify"
	if len(args) > 0 {
		op = strings.TrimSpace(args[0])
	}
	st, err := openStore()
	if err != nil {
		return err
	}
	defer st.Close()

	approved, err := st.IsFailoverApproved(context.Background(), op)
	if err != nil {
		return err
	}

	if flagJSON {
		res := map[string]any{
			"approved":  approved,
			"operation": op,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
	} else {
		if approved {
			fmt.Printf("Paid failover for %q is currently approved.\n", op)
		} else {
			fmt.Printf("Paid failover for %q is NOT approved.\n", op)
		}
	}

	if !approved {
		os.Exit(1)
	}
	return nil
}
