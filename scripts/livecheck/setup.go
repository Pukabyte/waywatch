package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type setupOpts struct {
	common
	admin, adminPasswordEnv string
	user, passwordEnv       string
	media                   string
	keyOut                  string
	installPR               bool
}

// runSetup prepares a fresh test server. Each step is idempotent so setup
// can be re-run against a server that is already partly set up.
func runSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	var o setupOpts
	o.register(fs)
	fs.StringVar(&o.admin, "admin", "livecheck-admin", "administrator account to create or sign in with")
	fs.StringVar(&o.adminPasswordEnv, "admin-password-env", "WAYWATCH_LIVECHECK_ADMIN_PASSWORD", "environment variable holding the administrator password")
	fs.StringVar(&o.user, "user", "viewer", "ordinary (non-administrator) account to create")
	fs.StringVar(&o.passwordEnv, "password-env", "WAYWATCH_LIVECHECK_PASSWORD", "environment variable holding the ordinary user's password")
	fs.StringVar(&o.media, "media", "", "folder with movies/ and music/ sub-folders of test clips")
	fs.StringVar(&o.keyOut, "key-out", "", "write the created API key to this file (mode 0600); required")
	fs.BoolVar(&o.installPR, "install-playback-reporting", false, "install the Playback Reporting plugin from the server's official plugin catalog and restart the server")
	_ = fs.Parse(args)
	if err := o.validate(); err != nil {
		return err
	}
	if o.keyOut == "" || o.media == "" {
		return errors.New("-key-out and -media are required")
	}
	adminPW, err := secretEnv(o.adminPasswordEnv, "administrator password")
	if err != nil {
		return err
	}
	userPW, err := secretEnv(o.passwordEnv, "user password")
	if err != nil {
		return err
	}
	media, err := filepath.Abs(o.media)
	if err != nil {
		return err
	}
	ctx, cancel := withTimeout(context.Background(), o.timeout)
	defer cancel()
	rep := &Report{Provider: o.provider, URL: o.url, out: os.Stdout, secrets: []string{adminPW, userPW}}

	c, err := newMBClient(o.provider, o.url, "Waywatch livecheck setup", "livecheck", "livecheck-setup")
	if err != nil {
		return err
	}
	step := func(name string, fn func() (string, error)) error {
		var ferr error
		rep.Run(name, func() (Status, string, any) {
			d, err := fn()
			if err != nil {
				ferr = err
				return Fail, err.Error(), nil
			}
			return Pass, d, nil
		})
		return ferr
	}

	if err := step("startup_wizard", func() (string, error) { return c.startupWizard(ctx, o.admin, adminPW) }); err != nil {
		return err
	}
	if err := step("admin_sign_in", func() (string, error) { return "signed in", c.signIn(ctx, o.admin, adminPW) }); err != nil {
		return err
	}
	if err := step("ordinary_user", func() (string, error) { return c.ensureUser(ctx, o.user, userPW) }); err != nil {
		return err
	}
	var key string
	if err := step("api_key", func() (string, error) {
		var err error
		key, err = c.ensureAPIKey(ctx, "Waywatch livecheck")
		if err != nil {
			return "", err
		}
		rep.secrets = append(rep.secrets, key)
		return "written to " + o.keyOut, os.WriteFile(o.keyOut, []byte(key+"\n"), 0o600)
	}); err != nil {
		return err
	}
	for _, lib := range []struct{ name, ctype, dir string }{{"Movies", "movies", "movies"}, {"Music", "music", "music"}, {"Shows", "tvshows", "shows"}} {
		if lib.ctype == "tvshows" {
			if _, err := os.Stat(filepath.Join(media, lib.dir)); err != nil {
				continue // the shows folder is optional
			}
		}
		if err := step("library_"+lib.ctype, func() (string, error) {
			return c.ensureLibrary(ctx, lib.name, lib.ctype, filepath.Join(media, lib.dir))
		}); err != nil {
			return err
		}
	}
	if err := step("library_scan", func() (string, error) {
		// A scan started while another library is being added can miss it;
		// one full refresh (POST /Library/Refresh) picks everything up.
		if err := c.do(ctx, http.MethodPost, "/Library/Refresh", nil, nil, nil); err != nil {
			return "", err
		}
		return c.waitForItems(ctx, 3, 4*time.Minute)
	}); err != nil {
		return err
	}
	if o.installPR {
		if err := step("playback_reporting", func() (string, error) { return c.installPlaybackReporting(ctx, o.admin, adminPW) }); err != nil {
			return err
		}
	}
	rep.summary()
	return nil
}

// startupWizard completes the first-run wizard when it is still open.
func (c *mbClient) startupWizard(ctx context.Context, admin, password string) (string, error) {
	var cfg map[string]any
	if err := c.do(ctx, http.MethodGet, "/Startup/Configuration", nil, nil, &cfg); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403) {
			return "already completed", nil
		}
		return "", err
	}
	conf := map[string]string{"UICulture": "en-US", "MetadataCountryCode": "US", "PreferredMetadataLanguage": "en"}
	user := map[string]string{"Name": admin, "Password": password}
	var confBody, userBody any = conf, user
	if c.kind == "emby" {
		// Emby's wizard pages post form data.
		confBody = url.Values{"UICulture": {"en-US"}, "MetadataCountryCode": {"US"}, "PreferredMetadataLanguage": {"en"}}
		userBody = url.Values{"Name": {admin}, "Password": {password}}
	}
	if err := c.do(ctx, http.MethodPost, "/Startup/Configuration", nil, confBody, nil); err != nil {
		return "", err
	}
	if err := c.do(ctx, http.MethodGet, "/Startup/User", nil, nil, nil); err != nil {
		return "", err
	}
	if err := c.do(ctx, http.MethodPost, "/Startup/User", nil, userBody, nil); err != nil {
		return "", err
	}
	if c.kind == "jellyfin" {
		if err := c.do(ctx, http.MethodPost, "/Startup/RemoteAccess", nil,
			map[string]bool{"EnableRemoteAccess": false, "EnableAutomaticPortMapping": false}, nil); err != nil {
			return "", err
		}
	}
	if err := c.do(ctx, http.MethodPost, "/Startup/Complete", nil, nil, nil); err != nil {
		return "", err
	}
	return "completed with administrator " + admin, nil
}

type mbUser struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Policy struct {
		IsAdministrator bool `json:"IsAdministrator"`
	} `json:"Policy"`
}

func (c *mbClient) listUsers(ctx context.Context) ([]mbUser, error) {
	if c.kind == "emby" {
		var res struct {
			Items []mbUser `json:"Items"`
		}
		err := c.do(ctx, http.MethodGet, "/Users/Query", nil, nil, &res)
		return res.Items, err
	}
	var users []mbUser
	err := c.do(ctx, http.MethodGet, "/Users", nil, nil, &users)
	return users, err
}

// ensureUser creates an ordinary account with a password.
func (c *mbClient) ensureUser(ctx context.Context, name, password string) (string, error) {
	users, err := c.listUsers(ctx)
	if err != nil {
		return "", err
	}
	for _, u := range users {
		if strings.EqualFold(u.Name, name) {
			if u.Policy.IsAdministrator {
				return "", fmt.Errorf("user %q exists and is an administrator", name)
			}
			return "exists", nil
		}
	}
	var created mbUser
	if err := c.do(ctx, http.MethodPost, "/Users/New", nil, map[string]string{"Name": name, "Password": password}, &created); err != nil {
		return "", err
	}
	if c.kind == "emby" {
		// Emby's CreateUserByName has no password; set it separately.
		if err := c.do(ctx, http.MethodPost, "/Users/"+created.ID+"/Password", nil,
			map[string]any{"Id": created.ID, "NewPw": password}, nil); err != nil {
			return "", err
		}
	}
	return "created " + name, nil
}

// ensureAPIKey creates an API key for app (POST /Auth/Keys) and returns it.
func (c *mbClient) ensureAPIKey(ctx context.Context, app string) (string, error) {
	type keyInfo struct {
		AccessToken string `json:"AccessToken"`
		AppName     string `json:"AppName"`
	}
	list := func() ([]keyInfo, error) {
		var res struct {
			Items []keyInfo `json:"Items"`
		}
		err := c.do(ctx, http.MethodGet, "/Auth/Keys", nil, nil, &res)
		return res.Items, err
	}
	keys, err := list()
	if err != nil {
		return "", err
	}
	for _, k := range keys {
		if k.AppName == app && k.AccessToken != "" {
			return k.AccessToken, nil
		}
	}
	param := "app"
	if c.kind == "emby" {
		param = "App"
	}
	if err := c.do(ctx, http.MethodPost, "/Auth/Keys", url.Values{param: {app}}, nil, nil); err != nil {
		return "", err
	}
	if keys, err = list(); err != nil {
		return "", err
	}
	for _, k := range keys {
		if k.AppName == app && k.AccessToken != "" {
			return k.AccessToken, nil
		}
	}
	return "", errors.New("the new API key is not in GET /Auth/Keys")
}

// ensureLibrary adds a library. Internet metadata fetchers are switched off
// so the test library never looks the clips up online.
func (c *mbClient) ensureLibrary(ctx context.Context, name, ctype, dir string) (string, error) {
	if _, err := os.Stat(dir); err != nil {
		return "", err
	}
	type folder struct {
		Name string `json:"Name"`
	}
	var folders []folder
	if c.kind == "emby" {
		var res struct {
			Items []folder `json:"Items"`
		}
		if err := c.do(ctx, http.MethodGet, "/Library/VirtualFolders/Query", nil, nil, &res); err != nil {
			return "", err
		}
		folders = res.Items
	} else if err := c.do(ctx, http.MethodGet, "/Library/VirtualFolders", nil, nil, &folders); err != nil {
		return "", err
	}
	for _, f := range folders {
		if f.Name == name {
			return "exists", nil
		}
	}
	var typeOpts []map[string]any
	for _, itemType := range libraryItemTypes[ctype] {
		o := map[string]any{"Type": itemType, "MetadataFetchers": []string{}}
		if ctype == "movies" {
			// Local frame extraction only, so the artwork check has an image.
			o["ImageFetchers"] = localImageFetchers[c.kind]
		}
		typeOpts = append(typeOpts, o)
	}
	opts := map[string]any{
		"EnableRealtimeMonitor": false,
		"MetadataSavers":        []string{},
		"TypeOptions":           typeOpts,
	}
	if c.kind == "emby" {
		body := map[string]any{"Name": name, "CollectionType": ctype, "Paths": []string{dir}, "RefreshLibrary": true, "LibraryOptions": opts}
		if err := c.do(ctx, http.MethodPost, "/Library/VirtualFolders", nil, body, nil); err != nil {
			return "", err
		}
	} else {
		q := url.Values{"name": {name}, "collectionType": {ctype}, "paths": {dir}, "refreshLibrary": {"true"}}
		if err := c.do(ctx, http.MethodPost, "/Library/VirtualFolders", q, map[string]any{"LibraryOptions": opts}, nil); err != nil {
			return "", err
		}
	}
	return "created " + name + " (" + ctype + ")", nil
}

// libraryItemTypes are the item types of each library kind whose internet
// metadata fetchers are switched off.
var libraryItemTypes = map[string][]string{
	"movies":  {"Movie"},
	"music":   {"Audio"},
	"tvshows": {"Series", "Season", "Episode"},
}

// localImageFetchers are the image providers that read the media file
// itself, as listed by GET /Libraries/AvailableOptions.
var localImageFetchers = map[string][]string{
	"jellyfin": {"Embedded Image Extractor", "Screen Grabber"},
	"emby":     {"Image Capture"},
}

// waitForItems polls until the scan has found at least n playable items.
func (c *mbClient) waitForItems(ctx context.Context, n int, limit time.Duration) (string, error) {
	deadline := time.Now().Add(limit)
	for {
		var res struct {
			TotalRecordCount int `json:"TotalRecordCount"`
		}
		q := url.Values{"Recursive": {"true"}, "IncludeItemTypes": {"Movie,Audio"}, "Limit": {"0"}}
		if c.kind == "jellyfin" {
			q = url.Values{"recursive": {"true"}, "includeItemTypes": {"Movie,Audio"}, "limit": {"0"}, "enableTotalRecordCount": {"true"}}
		}
		err := c.do(ctx, http.MethodGet, "/Items", q, nil, &res)
		if err == nil && res.TotalRecordCount >= n {
			return fmt.Sprintf("%d playable items", res.TotalRecordCount), nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("only %d items after %s (last error: %v)", res.TotalRecordCount, limit, err)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// installPlaybackReporting installs the plugin from the server's configured
// official catalog (GET /Packages, POST /Packages/Installed/{name}), restarts
// the server (POST /System/Restart) and waits until the plugin is listed.
func (c *mbClient) installPlaybackReporting(ctx context.Context, admin, password string) (string, error) {
	type pkg struct {
		Name     string `json:"name"`
		NameE    string `json:"Name"`
		GUID     string `json:"guid"`
		GUIDE    string `json:"guid_"`
		Versions []struct {
			Version string `json:"version"`
		} `json:"versions"`
	}
	type plugin struct {
		Name string `json:"Name"`
	}
	hasPlugin := func() bool {
		var raw []plugin
		if c.do(ctx, http.MethodGet, "/Plugins", nil, nil, &raw) != nil {
			return false
		}
		for _, p := range raw {
			if strings.EqualFold(p.Name, "Playback Reporting") {
				return true
			}
		}
		return false
	}
	if hasPlugin() {
		return "already installed", nil
	}
	var pkgs []map[string]any
	if err := c.do(ctx, http.MethodGet, "/Packages", nil, nil, &pkgs); err != nil {
		return "", err
	}
	var name, guid string
	for _, p := range pkgs {
		n, _ := p["name"].(string)
		if n == "" {
			n, _ = p["Name"].(string)
		}
		if strings.EqualFold(n, "Playback Reporting") {
			name = n
			for _, k := range []string{"guid", "Guid", "AssemblyGuid"} {
				if g, ok := p[k].(string); ok && g != "" {
					guid = g
				}
			}
		}
	}
	if name == "" {
		return "", fmt.Errorf("Playback Reporting is not in this server's plugin catalog (%d packages listed)", len(pkgs))
	}
	q := url.Values{}
	if guid != "" {
		if c.kind == "emby" {
			q.Set("AssemblyGuid", guid)
		} else {
			q.Set("assemblyGuid", guid)
		}
	}
	if err := c.do(ctx, http.MethodPost, "/Packages/Installed/"+url.PathEscape(name), q, nil, nil); err != nil {
		return "", err
	}
	// The package downloads in the background; give it time before restarting.
	time.Sleep(10 * time.Second)
	if err := c.do(ctx, http.MethodPost, "/System/Restart", nil, nil, nil); err != nil {
		return "", err
	}
	deadline := time.Now().Add(3 * time.Minute)
	time.Sleep(5 * time.Second)
	for time.Now().Before(deadline) {
		if c.signIn(ctx, admin, password) == nil && hasPlugin() {
			return "installed " + name + " " + guid + " from the catalog and restarted", nil
		}
		time.Sleep(3 * time.Second)
	}
	return "", errors.New("the plugin did not appear after the restart")
}
