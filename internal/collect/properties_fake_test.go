package collect

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// propertyValues serves GET /orgs/{o}/properties/values: every repo of the
// org in fixture order, per_page at a time (default 30, at most 100), each
// with the planted owner property and an unrelated cost-center property.
func (f *fakeGitHub) propertyValues(w http.ResponseWriter, r *http.Request, org string) {
	f.mu.Lock()
	denied := f.propsDenied[org]
	vals := f.props[org]
	f.mu.Unlock()
	if denied {
		writeJSON(w, 403, map[string]string{"message": "Resource not accessible by integration"})
		return
	}
	var names []string
	found := false
	for _, o := range f.fx.Orgs {
		if o.Login != org {
			continue
		}
		found = true
		for _, raw := range o.Repos {
			var repo struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(raw, &repo); err == nil {
				names = append(names, repo.Name)
			}
		}
	}
	if !found {
		writeJSON(w, 404, map[string]string{"message": "Not Found"})
		return
	}
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if per <= 0 {
		per = 30
	}
	if per > 100 {
		per = 100
	}
	if f.propsPageMax > 0 && per > f.propsPageMax {
		per = f.propsPageMax
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	start := min((page-1)*per, len(names))
	end := min(start+per, len(names))
	items := []map[string]any{}
	for i, n := range names[start:end] {
		props := []map[string]any{{"property_name": "cost-center", "value": "cc-" + strconv.Itoa(start+i)}}
		if v, ok := vals[n]; ok {
			props = append(props, map[string]any{"property_name": "team", "value": v})
		} else {
			props = append(props, map[string]any{"property_name": "team", "value": nil})
		}
		items = append(items, map[string]any{"repository_id": 1000 + start + i, "repository_name": n,
			"repository_full_name": org + "/" + n, "properties": props})
	}
	if end < len(names) {
		q := r.URL.Query()
		q.Set("page", strconv.Itoa(page+1))
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next"`, f.srv.URL, r.URL.Path, q.Encode()))
	}
	writeJSON(w, 200, items)
}
