package main

import (
	"errors"
	"time"
)

// Review sends the exact selected URL/name/description snapshot to the local
// page. It produces no file. The UI must first disclose query-string and note
// sensitivity, including running/errored jobs. Confirmation serializes only
// the matching locked snapshot, never a later best-effort selection.
type portablePlanExportReview struct {
	Token, Fingerprint string
	IDs                []string
	Expires            time.Time
}

func (a *App) reviewPortablePlanExport(ids []string) ([]portableSailDownloadPlan, string, error) {
	a.portablePlanExportReview = portablePlanExportReview{}
	plans, e := a.selectedPortableDownloadPlans(ids)
	if e != nil {
		return nil, "", e
	}
	if _, e = normalizePortablePlans(portableSailPlans{"Sail download plans", 1, plans}); e != nil {
		return nil, "", e
	}
	token := randomID(24)
	a.portablePlanExportReview = portablePlanExportReview{token, settingsToken(plans), append([]string(nil), ids...), time.Now().Add(10 * time.Minute)}
	return plans, token, nil
}
func (a *App) confirmPortablePlanExport(token string) ([]byte, error) {
	r := a.portablePlanExportReview
	if token == "" || r.Token != token || a.closing {
		return nil, errors.New("Plan export review expired or changed; review again")
	}
	a.portablePlanExportReview = portablePlanExportReview{}
	plans, e := a.selectedPortableDownloadPlans(r.IDs)
	if e != nil {
		return nil, e
	}
	if time.Now().After(r.Expires) || settingsToken(plans) != r.Fingerprint {
		return nil, errors.New("Plan export review expired or changed; review again")
	}
	return encodePortablePlans(plans)
}
