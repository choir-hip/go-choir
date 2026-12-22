package vmctl

import (
	"context"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The ring walk's view of a computer placed on another site. Home's ownership
// row of it is stale, so nothing about its state or release is read from that
// row: the site is asked, over the signed instruction channel
// (site_instruction.go). The walk only looks. It never wakes, enrolls or
// refreshes such a computer: the site watch does the refresh (site_watch.go).
// What cannot be seen is unobserved, never healthy.

// guestHealthStatuser is an endpoint that can answer a status with the guest's
// /health (SiteClient).
type guestHealthStatuser interface {
	StatusWithGuestHealth(ctx context.Context, c MoveComputer, placementEpoch int64) (EndpointStatus, error)
}

// ringSitePlaced is home's row of a computer and the placement that says
// another site, or no site, serves it.
type ringSitePlaced struct {
	own VMOwnership
	at  placedElsewhereResponse
}

// watchedRing: R0 and R5 are never passed unseen.
func watchedRing(r ringID) bool { return r == ringR0 || r == ringR5 }

// ringSiteObservations asks the sites about the computers of the sampled rings.
// R0 and R5 members are always listed (unobserved when not asked), so their
// ring is never passed as empty. Elsewhere a computer is listed only once it is
// seen on the release (the guards then apply to it): the walk cannot refresh
// it, so one that is behind holds no ring. During a rollback every computer of
// an opened ring is listed, seen before or not: it may run the release. ctx
// carries the tick's probe deadline.
func (h *Handler) ringSiteObservations(ctx context.Context, away []ringSitePlaced, sample bool) []ringMemberObs {
	if len(away) == 0 {
		return nil
	}
	sampled, to, rolledBack, known := h.ringWalkRunner().siteSampling()
	all := make([]ringMemberObs, len(away))
	sem := make(chan struct{}, ringProbeParallel)
	var wg sync.WaitGroup
	for i := range away {
		own, at := away[i].own, away[i].at
		id := stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
		all[i] = ringMemberObs{
			ComputerID: id, UserID: own.UserID, DesktopID: normalizeDesktopID(own.DesktopID), VMID: own.VMID,
			Ring:      ringForComputer(id, h.registry.WarmnessClassForOwnership(&own)),
			Held:      own.IsHeld(),
			Divergent: own.DivergenceStatus == "divergent",
			Layered:   h.layeredComputer(id),
			Remote:    true,
		}
		unobserved(&all[i], "placement "+at.State+" on "+at.SiteID+": not asked")
		if !sample || !sampled(all[i].Ring) || at.State != placement.StatePlaced || at.SiteID == "" {
			continue
		}
		wg.Add(1)
		go func(o *ringMemberObs, at placedElsewhereResponse) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				unobserved(o, "no probe slot before the tick deadline")
				return
			}
			h.observeSiteComputer(ctx, o, at, to.releaseFor(o.Layered))
		}(&all[i], at)
	}
	wg.Wait()
	var obs []ringMemberObs
	for _, o := range all {
		onTarget := o.Active && o.Release != "" && o.Release == to.releaseFor(o.Layered)
		// In a rolled-back walk sampled says the ring was opened.
		if watchedRing(o.Ring) || onTarget || known(o.Ring, o.ComputerID) || (rolledBack && sampled(o.Ring)) {
			obs = append(obs, o)
		}
	}
	return obs
}

func unobserved(o *ringMemberObs, why string) {
	o.Active, o.Release, o.Unobserved = false, "", true
	o.Health = &ringHealth{Unprobed: true, Detail: why}
}

// observeSiteComputer fills o with what the placement's site says now.
func (h *Handler) observeSiteComputer(ctx context.Context, o *ringMemberObs, at placedElsewhereResponse, target string) {
	m := h.mover
	if m == nil || m.Computer == nil || m.Endpoints == nil {
		unobserved(o, "no site client")
		return
	}
	c, err := m.Computer(ctx, o.ComputerID)
	if err != nil {
		unobserved(o, "the computer cannot be read from the registry")
		return
	}
	ep, err := m.Endpoints(ctx, at.SiteID)
	if err != nil {
		unobserved(o, "no endpoint for "+at.SiteID)
		return
	}
	asker, ok := ep.(guestHealthStatuser)
	if !ok {
		unobserved(o, at.SiteID+" cannot be asked for the guest's health")
		return
	}
	st, err := asker.StatusWithGuestHealth(ctx, c, at.Epoch)
	switch {
	case err != nil:
		unobserved(o, ringPrintable(at.SiteID+" did not answer: "+err.Error(), 300))
		return
	case st.Site != at.SiteID:
		unobserved(o, "the answer for "+at.SiteID+" names another site")
		return
	case st.Unknown:
		unobserved(o, at.SiteID+" cannot say whether it runs")
		return
	case st.Running && st.StartedAtMove != at.Epoch:
		unobserved(o, at.SiteID+" runs it under another placement epoch")
		return
	}
	o.Unobserved, o.Health, o.Epoch = false, nil, st.BootEpoch
	if !st.Running {
		return // proven down
	}
	o.Active, o.Release = true, st.RunningRelease
	// The site's rule for "behind" (EndpointStatus.runsLaunchRelease): a guest
	// with the launch release's content is not restarted, so it runs it.
	if target != "" && st.LaunchRelease == target && st.runsLaunchRelease() {
		o.Release = target
	}
	if o.Release == "" {
		// It may be the release a rollback took back.
		unobserved(o, at.SiteID+" runs it but does not say on which release")
		return
	}
	if o.Health = st.GuestHealth; o.Health == nil {
		o.Health = &ringHealth{Unprobed: true, Detail: at.SiteID + " does not report the guest's /health"}
	}
}

// siteSampling is which rings' site computers this tick asks about, the walk's
// target, and which computers the walk already lists in a ring. A rolled-back
// walk keeps looking at its opened rings (rolledBack).
func (r *ringWalkRunner) siteSampling() (sample func(ringID) bool, to ringReleasePair, rolledBack bool, known func(ringID, string) bool) {
	sample, to, walking := r.sampleTargets()
	r.mu.Lock()
	defer r.mu.Unlock()
	members := map[ringID]map[string]bool{}
	if w := r.state.Walk; w != nil {
		for _, p := range w.Rings {
			members[p.Ring] = map[string]bool{}
			for id := range p.Members {
				members[p.Ring][id] = true
			}
		}
		if !walking && w.Status == ringWalkRolledBack {
			to, rolledBack = w.To, true
			sample = func(ring ringID) bool { return members[ring] != nil }
		}
	}
	return sample, to, rolledBack, func(ring ringID, id string) bool { return members[ring][id] }
}

// ringSiteNotHealthy lists a watched ring's site computers not seen healthy on
// the release at this tick, a held or divergent one included. A site computer
// has no crash records here, so an earlier healthy sample never closes R0 or R5
// over one that cannot be vouched for now.
func ringSiteNotHealthy(p *ringProgress, members []ringMemberObs, to ringReleasePair) []string {
	if !watchedRing(p.Ring) {
		return nil
	}
	var out []string
	for _, o := range members {
		if !o.Remote {
			continue
		}
		h := o.Health
		if !o.Held && !o.Divergent && o.Active && o.Release != "" && o.Release == to.releaseFor(o.Layered) && h != nil && h.Answered && h.Status == 200 && !h.Wedged {
			continue
		}
		why := o.ComputerID
		switch {
		case o.Held:
			why += " (held)"
		case o.Divergent:
			why += " (divergent)"
		case h != nil && h.Detail != "":
			why += " (" + h.Detail + ")"
		}
		out = append(out, why)
	}
	return out
}
