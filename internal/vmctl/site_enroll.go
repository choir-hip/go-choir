package vmctl

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The operator's enrolment of a site (docs/reference/COLD-MOVE.md, "Enrolling a
// site"):
//
//	GET  /internal/vmctl/sites   every site row
//	POST /internal/vmctl/sites   {site_id, host_key_id, endpoint, class?, arch?, backend?, capacity?}
//
// The same callers as the move routes (an internal operator with the host
// credential, never a relayed request) and only the home's vmctl. A POST is an
// upsert that never changes the home's row and changes a site that holds a
// computer only to the fields it already has; a new site starts `joining`, and
// the state route makes it active. The endpoint is where home's vmctl reaches the
// site's, read at the time of every move.

type enrollRequest struct {
	SiteID    string `json:"site_id"`
	HostKeyID string `json:"host_key_id"`
	Endpoint  string `json:"endpoint"`
	Class     string `json:"class,omitempty"`
	Arch      string `json:"arch,omitempty"`
	Backend   string `json:"backend,omitempty"`
	Capacity  string `json:"capacity,omitempty"`
}

// HandleSites handles /internal/vmctl/sites.
func (h *Handler) HandleSites(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !isInternalCaller(r) || placement.Relayed(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	if h.placements == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "sites are unavailable: no control database"})
		return
	}
	self, err := h.placements.Site(r.Context(), h.placementSiteID)
	if err != nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "this host's site row cannot be read: " + err.Error()})
		return
	}
	if !self.HasRole(placement.RoleHome) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "only the home's vmctl enrols sites; this host is " + self.ID})
		return
	}
	if r.Method == http.MethodGet {
		sites, err := h.placements.Sites(r.Context())
		if err != nil {
			writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: err.Error()})
			return
		}
		writeVMCTLJSON(w, http.StatusOK, map[string]any{"site_id": h.placementSiteID, "sites": sites, "count": len(sites)})
		return
	}
	var req enrollRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "invalid JSON body"})
		return
	}
	site, created, err := h.placements.EnrollSite(r.Context(), placement.SiteEnrollment{
		ID: req.SiteID, HostKeyID: req.HostKeyID, Endpoint: req.Endpoint,
		Class: req.Class, Arch: req.Arch, Backend: req.Backend, Capacity: req.Capacity,
	})
	switch {
	case errors.Is(err, placement.ErrNoTunnel):
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
	case errors.Is(err, placement.ErrInvalid):
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
	case errors.Is(err, placement.ErrSiteInUse):
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
	case err != nil:
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: err.Error()})
	case created:
		log.Printf("vmctl: site %s enrolled (joining, epoch %d, endpoint %s)", site.ID, site.Epoch, site.Endpoint)
		writeVMCTLJSON(w, http.StatusCreated, site)
	default:
		writeVMCTLJSON(w, http.StatusOK, site)
	}
}
