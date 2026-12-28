package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/geo"
)

// Offline IP geolocation (docs/privacy.md). Off unless an administrator
// configures a local MaxMind-format database; nothing is ever looked up on
// the network. Without users.view_ip the privacy settings decide: masking
// "hidden" turns locations off for the caller, "network" keeps countries.
func (s *Server) geoRoutes() []route {
	return []route{
		{"GET", "/api/v1/geo/status", "Geolocation", "Whether offline geolocation is available to the caller, and whether at city level", false, P(auth.PermStatsView), s.geoStatus},
		{"GET", "/api/v1/geo/settings", "Geolocation", "Geolocation settings (path of the local .mmdb database) and the state of the loaded database", false, P(auth.PermSettingsManage), s.getGeoSettings},
		{"PATCH", "/api/v1/geo/settings", "Geolocation", "Set the path of the local .mmdb database; an empty path turns geolocation off", false, P(auth.PermSettingsManage), s.updateGeoSettings},
		{"GET", "/api/v1/stats/locations", "Statistics", "Plays and users by country and city for a range (from, to in Unix ms; server_id); available=false when geolocation is off or hidden from the caller", false, P(auth.PermStatsView), s.statsLocations},
		{"GET", "/api/v1/users/{id}/locations", "Users", "Places a media account played from (offline geolocation of stored addresses); available=false when off or hidden from the caller", false, P(auth.PermUsersView), s.userLocations},
		{"GET", "/api/v1/people/{id}/locations", "Users", "Places a linked person played from across their accounts in the caller's server scope; available=false when off or hidden from the caller", false, P(auth.PermUsersView), s.personLocations},
	}
}

func (s *Server) canViewIP(r *http.Request) bool { return principal(r).Can(auth.PermUsersViewIP) }

func (s *Server) geoStatus(w http.ResponseWriter, r *http.Request) error {
	allowed, city := s.Geo.Available(r.Context(), s.canViewIP(r))
	st := s.Geo.Status(r.Context())
	return ok(w, map[string]any{
		"available": allowed,
		"cities":    allowed && city && st.HasCities,
	})
}

func (s *Server) getGeoSettings(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"settings": s.Geo.Settings(r.Context()), "status": s.Geo.Status(r.Context())})
}

func (s *Server) updateGeoSettings(w http.ResponseWriter, r *http.Request) error {
	var in geo.Settings
	if err := decode(r, &in); err != nil {
		return err
	}
	prev := s.Geo.Settings(r.Context())
	if err := s.Geo.Update(r.Context(), in); err != nil {
		if errors.Is(err, geo.ErrInvalid) {
			return &apiError{Status: http.StatusBadRequest, Code: "invalid_geo_database", Message: err.Error(),
				Hint: "Use the absolute path of a MaxMind-format .mmdb file that Waywatch can read, such as GeoLite2-City.mmdb or a DB-IP Lite database."}
		}
		return err
	}
	s.audit(r, "geo.settings_updated", "", map[string]any{"from": prev.DatabasePath != "", "to": in.DatabasePath != ""})
	return ok(w, map[string]any{"settings": s.Geo.Settings(r.Context()), "status": s.Geo.Status(r.Context())})
}

func (s *Server) statsLocations(w http.ResponseWriter, r *http.Request) error {
	f, err := statsFilter(r)
	if err != nil {
		return err
	}
	rep, avail, err := s.Geo.Locations(r.Context(), f, s.canViewIP(r))
	if err != nil {
		return err
	}
	if !avail {
		return ok(w, map[string]any{"available": false})
	}
	return ok(w, struct {
		Available bool `json:"available"`
		geo.Report
	}{true, rep})
}

func (s *Server) placesResponse(w http.ResponseWriter, r *http.Request, ids []int64) error {
	places, avail, err := s.Geo.PlacesForUsers(r.Context(), ids, principal(r).ServerScope, s.canViewIP(r))
	if err != nil {
		return err
	}
	if !avail {
		return ok(w, map[string]any{"available": false, "places": []geo.SeenPlace{}})
	}
	if places == nil {
		places = []geo.SeenPlace{}
	}
	return ok(w, map[string]any{"available": true, "places": places})
}

// visibleUserID is the media account in the path, or not found when it does
// not exist or is on a server outside the caller's scope.
func (s *Server) visibleUserID(r *http.Request) (int64, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return 0, err
	}
	var server int64
	err = s.DB.R.QueryRowContext(r.Context(), `SELECT server_id FROM media_users WHERE id=?`, id).Scan(&server)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !principal(r).CanServer(server)) {
		return 0, notFound("User not found.")
	}
	return id, err
}

// visiblePersonAccounts lists the accounts of the person in the path that are
// on servers in the caller's scope.
func (s *Server) visiblePersonAccounts(r *http.Request) ([]int64, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	p, err := s.peopleStore().Get(r.Context(), id, principal(r).ServerScope)
	if err != nil {
		return nil, peopleErr(err, "Person")
	}
	ids := make([]int64, 0, len(p.Accounts))
	for _, a := range p.Accounts {
		ids = append(ids, a.ID)
	}
	return ids, nil
}

func (s *Server) userLocations(w http.ResponseWriter, r *http.Request) error {
	id, err := s.visibleUserID(r)
	if err != nil {
		return err
	}
	return s.placesResponse(w, r, []int64{id})
}

func (s *Server) personLocations(w http.ResponseWriter, r *http.Request) error {
	ids, err := s.visiblePersonAccounts(r)
	if err != nil {
		return err
	}
	return s.placesResponse(w, r, ids)
}
