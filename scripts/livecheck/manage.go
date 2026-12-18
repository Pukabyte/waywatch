package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// runManage checks providers.UserManager against a TEST server: it disables
// and re-enables an ordinary account through the adapter and verifies on the
// server that the account really cannot sign in while disabled, that every
// other policy field survives the round trip, and that administrators are
// refused. It changes the account's policy (it first sets a few marker
// values), so run it only against a disposable server.
func runManage(args []string) error {
	fs := flag.NewFlagSet("manage", flag.ExitOnError)
	var o common
	o.register(fs)
	user := fs.String("user", "viewer", "ordinary account to disable and enable again")
	passwordEnv := fs.String("password-env", "WAYWATCH_LIVECHECK_PASSWORD", "environment variable holding that account's password")
	admin := fs.String("admin", "livecheck-admin", "administrator account that must be refused")
	verbose := fs.Bool("v", false, "print the data behind each result")
	_ = fs.Parse(args)
	if err := o.validate(); err != nil {
		return err
	}
	key, err := o.apiKey()
	if err != nil {
		return err
	}
	pw, err := secretEnv(*passwordEnv, "user password")
	if err != nil {
		return err
	}
	ctx, cancel := withTimeout(context.Background(), o.timeout)
	defer cancel()
	rep := &Report{Provider: o.provider, URL: o.url, Started: time.Now().UTC(), out: os.Stdout, verbose: *verbose, secrets: []string{key, pw}}
	fmt.Printf("livecheck manage: %s at %s\n\n", o.provider, o.url)

	p, err := newProvider(o.provider, o.url, key, "waywatch-livecheck")
	if err != nil {
		return err
	}
	um, ok := p.(providers.UserManager)
	if !ok {
		return fmt.Errorf("the %s adapter cannot enable or disable users", o.provider)
	}
	ul, ok := p.(providers.UserLister)
	if !ok {
		return fmt.Errorf("the %s adapter cannot list users", o.provider)
	}
	// The raw client reads and writes policies with the API key, outside the
	// adapter, so the adapter's result is checked independently.
	raw, err := newMBClient(o.provider, o.url, "Waywatch livecheck manage", "livecheck", "livecheck-manage")
	if err != nil {
		return err
	}
	raw.token = key

	var userID, adminID string
	if rep.Run("find_accounts", func() (Status, string, any) {
		users, err := ul.Users(ctx)
		if err != nil {
			return Fail, errText(err), nil
		}
		for _, u := range users {
			switch {
			case strings.EqualFold(u.Name, *user) && !u.IsAdmin:
				userID = u.ID
			case strings.EqualFold(u.Name, *admin) && u.IsAdmin:
				adminID = u.ID
			}
		}
		if userID == "" || adminID == "" {
			return Fail, fmt.Sprintf("need ordinary user %q and administrator %q", *user, *admin), users
		}
		return Pass, "ordinary " + userID + ", administrator " + adminID, nil
	}) != Pass {
		rep.summary()
		return errors.New("accounts not found")
	}

	signIn := func() error {
		c, err := newMBClient(o.provider, o.url, "Waywatch livecheck manage", "livecheck", randomID("livecheck-signin-"))
		if err != nil {
			return err
		}
		return c.signIn(ctx, *user, pw)
	}

	// Marker values that differ from a new account's defaults, so a reset of
	// any of them would show in the comparison.
	rep.Run("set_markers", func() (Status, string, any) {
		pol, err := readPolicy(ctx, raw, userID)
		if err != nil {
			return Fail, err.Error(), nil
		}
		markers := map[string]any{
			"EnableContentDownloading":   false,
			"EnableRemoteAccess":         false,
			"MaxActiveSessions":          3,
			"RemoteClientBitrateLimit":   4000000,
			"LoginAttemptsBeforeLockout": 7,
			"BlockedTags":                []string{"livecheck-marker"},
		}
		for k, v := range markers {
			b, _ := json.Marshal(v)
			pol[k] = b
		}
		if err := raw.do(ctx, http.MethodPost, "/Users/"+url.PathEscape(userID)+"/Policy", nil, pol, nil); err != nil {
			return Fail, err.Error(), nil
		}
		return Pass, "set " + strings.Join(sortedKeys(markers), ", "), nil
	})

	var before map[string]json.RawMessage
	rep.Run("signin_enabled", func() (Status, string, any) {
		var err error
		if before, err = readPolicy(ctx, raw, userID); err != nil {
			return Fail, err.Error(), nil
		}
		if err := signIn(); err != nil {
			return Fail, "an enabled account could not sign in: " + err.Error(), nil
		}
		return Pass, "signed in", nil
	})

	// A token issued before the account is disabled.
	held, _ := newMBClient(o.provider, o.url, "Waywatch livecheck manage", "livecheck", randomID("livecheck-held-"))
	heldErr := held.signIn(ctx, *user, pw)

	rep.Run("disable", func() (Status, string, any) {
		if err := um.SetUserDisabled(ctx, userID, true); err != nil {
			return Fail, errText(err), nil
		}
		after, err := readPolicy(ctx, raw, userID)
		if err != nil {
			return Fail, err.Error(), nil
		}
		diff := policyDiff(before, after)
		if len(diff) != 1 || diff[0] != "IsDisabled" || string(after["IsDisabled"]) != "true" {
			return Fail, "policy fields changed: " + strings.Join(diff, ", "), map[string]any{"before": before, "after": after}
		}
		return Pass, fmt.Sprintf("only IsDisabled changed (%d policy fields compared)", len(after)), nil
	})
	rep.Run("listed_disabled", func() (Status, string, any) {
		users, err := ul.Users(ctx)
		if err != nil {
			return Fail, errText(err), nil
		}
		for _, u := range users {
			if u.ID == userID {
				if u.IsDisabled {
					return Pass, "Users() reports the account as disabled", nil
				}
				return Fail, "Users() still reports the account as enabled", u
			}
		}
		return Fail, "account missing from Users()", nil
	})
	rep.Run("signin_refused", func() (Status, string, any) {
		err := signIn()
		if err == nil {
			return Fail, "a disabled account signed in", nil
		}
		var ae *apiError
		if errors.As(err, &ae) {
			return Pass, fmt.Sprintf("refused with HTTP %d", ae.Status), nil
		}
		return Fail, err.Error(), nil
	})
	rep.Run("existing_token", func() (Status, string, any) {
		if heldErr != nil {
			return Skip, "no token was issued before disabling: " + heldErr.Error(), nil
		}
		var me struct {
			ID string `json:"Id"`
		}
		err := held.do(ctx, http.MethodGet, "/Users/"+url.PathEscape(userID), nil, nil, &me)
		var ae *apiError
		switch {
		case err == nil:
			return Info, "a token issued before disabling still works", nil
		case errors.As(err, &ae):
			return Info, fmt.Sprintf("a token issued before disabling is refused with HTTP %d", ae.Status), nil
		}
		return Info, err.Error(), nil
	})
	rep.Run("disable_again", func() (Status, string, any) {
		if err := um.SetUserDisabled(ctx, userID, true); err != nil {
			return Fail, errText(err), nil
		}
		return Pass, "no error for an account already disabled", nil
	})
	rep.Run("enable", func() (Status, string, any) {
		if err := um.SetUserDisabled(ctx, userID, false); err != nil {
			return Fail, errText(err), nil
		}
		after, err := readPolicy(ctx, raw, userID)
		if err != nil {
			return Fail, err.Error(), nil
		}
		if diff := policyDiff(before, after); len(diff) > 0 {
			return Fail, "policy differs from before the round trip: " + strings.Join(diff, ", "), map[string]any{"before": before, "after": after}
		}
		return Pass, "policy identical to before the round trip", nil
	})
	rep.Run("signin_restored", func() (Status, string, any) {
		if err := signIn(); err != nil {
			return Fail, "the re-enabled account could not sign in: " + err.Error(), nil
		}
		return Pass, "signed in", nil
	})
	rep.Run("admin_refused", func() (Status, string, any) {
		adminBefore, err := readPolicy(ctx, raw, adminID)
		if err != nil {
			return Fail, err.Error(), nil
		}
		err = um.SetUserDisabled(ctx, adminID, true)
		var pe *providers.Error
		if !errors.As(err, &pe) || pe.Kind != providers.ErrUnsupported {
			return Fail, fmt.Sprintf("expected an unsupported error, got %v", err), nil
		}
		adminAfter, rerr := readPolicy(ctx, raw, adminID)
		if rerr != nil {
			return Fail, rerr.Error(), nil
		}
		if diff := policyDiff(adminBefore, adminAfter); len(diff) > 0 {
			return Fail, "administrator policy changed: " + strings.Join(diff, ", "), nil
		}
		return Pass, errText(err), nil
	})
	rep.summary()
	if n := rep.Failed(); n > 0 {
		return fmt.Errorf("%d check(s) failed", n)
	}
	return nil
}

// readPolicy reads a user's policy as raw JSON fields (GET /Users/{id}).
func readPolicy(ctx context.Context, c *mbClient, userID string) (map[string]json.RawMessage, error) {
	var u struct {
		Policy map[string]json.RawMessage `json:"Policy"`
	}
	if err := c.do(ctx, http.MethodGet, "/Users/"+url.PathEscape(userID), nil, nil, &u); err != nil {
		return nil, err
	}
	if len(u.Policy) == 0 {
		return nil, errors.New("user has no policy")
	}
	return u.Policy, nil
}

// policyDiff lists the fields whose JSON values differ semantically.
func policyDiff(a, b map[string]json.RawMessage) []string {
	var out []string
	for k := range a {
		if !sameJSON(a[k], b[k]) {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func sameJSON(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return string(a) == string(b)
	}
	return reflect.DeepEqual(x, y)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
