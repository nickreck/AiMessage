package wire

// Routes returns the routes the Guild client calls, as "METHOD /path" patterns in net/http's
// ServeMux syntax: {name} matches one path segment and {name...} the rest of the path. Every
// cloud service serves all of them; the admin dashboard's routes and the health check are not
// the client's and are not listed.
func Routes() []string {
	return []string{
		"GET /v1/me",
		"POST /v1/machines",
		"GET /v1/machines",
		"PUT /v1/repos/{o}/{r}/records/{kind}/{id...}",
		"GET /v1/repos/{o}/{r}/records",
		"GET /v1/repos/{o}/{r}/feed",
		"PUT /v1/repos/{o}/{r}/presence",
		"POST /v1/repos/{o}/{r}/commands",
		"GET /v1/repos/{o}/{r}/commands/{cid}",
		"POST /v1/repos/{o}/{r}/commands/{cid}/result",
		"PUT /v1/repos/{o}/{r}/push/{device}",
		"DELETE /v1/repos/{o}/{r}/push/{device}",
		"PUT /v1/me/records/reply/{id}",
		"GET /v1/me/records/reply/{id}",
		"PUT /v1/telemetry",
		"PUT /v1/estimates/records",
		"GET /v1/estimates/model",
	}
}
