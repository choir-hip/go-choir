package vmctl

import (
	"errors"
	"net/http"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The four service routes (build plan S2b). Each decodes its body strictly
// (sc.DecodeStrict: unknown fields, duplicate keys, trailing data are
// invalid_launch), hands the instruction and the body to the HostController
// method, and answers a typed refusal or {"ok":true}. The signed instruction
// is the only source of the service's id and of the placement epoch; the body's
// name is checked against it, never obeyed.

func serviceReply(w http.ResponseWriter, err error) {
	var r *sc.Refusal
	if errors.As(err, &r) {
		writeRefusal(w, err)
		return
	}
	reply(w, err)
}

func (s *SiteController) serviceStart(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var spec sc.ServiceStartSpec
	if err := sc.DecodeStrict(body, &spec); err != nil {
		serviceReply(w, err)
		return
	}
	if err := s.hc.StartService(spec, in); err != nil {
		serviceReply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *SiteController) serviceStop(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req sc.ServiceStopRequest
	if err := sc.DecodeStrict(body, &req); err != nil {
		serviceReply(w, err)
		return
	}
	if err := s.hc.StopService(req.Name, in); err != nil {
		serviceReply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *SiteController) serviceRestart(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req sc.ServiceRestartRequest
	if err := sc.DecodeStrict(body, &req); err != nil {
		serviceReply(w, err)
		return
	}
	if err := s.hc.RestartService(req.Name, req.BootEpoch, in); err != nil {
		serviceReply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *SiteController) serviceStatus(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	name, err := sc.ServiceStatusQuery(r.URL.RawQuery)
	if err != nil {
		serviceReply(w, err)
		return
	}
	st, err := s.hc.StatusService(name, in)
	if err != nil {
		serviceReply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, st)
}
