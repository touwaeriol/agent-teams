package httpapi

import (
	"context"
	"encoding/json"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Gates are kept as stored: 2.2.4 reads them after a rollback, nothing else does.
type Gates struct {
	Review     bool `json:"review"`
	Decision   bool `json:"decision"`
	MergeQueue bool `json:"merge_queue"`
}

// CISettings are kept as stored: 2.2.4 reads them after a rollback, nothing else does. What a lead does about
// GitHub CI is set in the workflows (core.ThreadDelivery).
type CISettings struct {
	Mode           string   `json:"mode,omitempty" enum:"checks,off,background"`
	Required       []string `json:"required"`
	AppearTimeoutS int      `json:"appear_timeout_s" minimum:"0"`
	TimeoutS       int      `json:"timeout_s" minimum:"0"`
	OnMissing      string   `json:"on_missing" enum:"pass,fail"`
}

// Delivery is DeliverySettings of api.md §2.
type Delivery struct {
	Gates              Gates      `json:"gates" deprecated:"true" doc:"Ignored and unused (older clients send and show it): the platform has no gates"`
	CI                 CISettings `json:"ci" deprecated:"true" doc:"Ignored and unused (older clients send and show it): what a lead does about GitHub CI is set in the workflows"`
	MergeMethod        string     `json:"merge_method" enum:"squash,merge,rebase"`
	ApprovalTimeoutS   *int       `json:"approval_timeout_s" nullable:"true"`
	NotifyOnAsk        bool       `json:"notify_on_ask"`
	LeadReviewTimeoutS int        `json:"lead_review_timeout_s" minimum:"10" maximum:"3600" doc:"Seconds the lead has before a request goes to the user"`
}

// GatesPatch, CIPatch and DeliveryPatch change only the fields they carry.
type GatesPatch struct {
	Review     *bool `json:"review,omitempty"`
	Decision   *bool `json:"decision,omitempty"`
	MergeQueue *bool `json:"merge_queue,omitempty"`
}

// CIPatch changes CI settings partially.
type CIPatch struct {
	Mode           *string  `json:"mode,omitempty" enum:"checks,off,background"`
	Required       []string `json:"required,omitempty"`
	AppearTimeoutS *int     `json:"appear_timeout_s,omitempty" minimum:"0"`
	TimeoutS       *int     `json:"timeout_s,omitempty" minimum:"0"`
	OnMissing      *string  `json:"on_missing,omitempty" enum:"pass,fail"`
}

// DeliveryPatch changes delivery settings partially.
type DeliveryPatch struct {
	Gates              *GatesPatch `json:"gates,omitempty" deprecated:"true" doc:"Ignored and unused (older clients send and show it): the platform has no gates"`
	CI                 *CIPatch    `json:"ci,omitempty" deprecated:"true" doc:"Ignored and unused (older clients send and show it): what a lead does about GitHub CI is set in the workflows"`
	MergeMethod        *string     `json:"merge_method,omitempty" enum:"squash,merge,rebase"`
	ApprovalTimeoutS   *int        `json:"approval_timeout_s,omitempty" minimum:"0"`
	NotifyOnAsk        *bool       `json:"notify_on_ask,omitempty"`
	LeadReviewTimeoutS *int        `json:"lead_review_timeout_s,omitempty" minimum:"10" maximum:"3600"`
}

func builtinDelivery() Delivery {
	return Delivery{Gates: Gates{Review: true, MergeQueue: true},
		CI:          CISettings{Mode: "checks", Required: []string{}, AppearTimeoutS: 300, TimeoutS: 3600, OnMissing: "pass"},
		MergeMethod: "squash", NotifyOnAsk: true, LeadReviewTimeoutS: core.DefaultLeadReviewSecs}
}

// deliveryDefault is the admin default (at_settings.delivery_default) over the built-in one.
func (s *Server) deliveryDefault(ctx context.Context) Delivery { return deliveryDefault(ctx, s.store) }

func deliveryDefault(ctx context.Context, st *store.Store) Delivery {
	d := builtinDelivery()
	var raw json.RawMessage
	if found, err := st.Setting(ctx, "delivery_default", &raw); err == nil && found {
		d = overlay(d, raw)
	}
	return d
}

// overlay decodes raw JSON over d; unknown or broken input leaves d unchanged.
func overlay(d Delivery, raw []byte) Delivery {
	if len(raw) == 0 {
		return d
	}
	next := d
	next.CI.Required = append([]string(nil), d.CI.Required...)
	if err := json.Unmarshal(raw, &next); err != nil {
		return d
	}
	if next.CI.Required == nil {
		next.CI.Required = []string{}
	}
	return next
}

// applyPatch is d with the fields p carries, but for gates and ci, which stay as stored (CISettings).
func applyPatch(d Delivery, p *DeliveryPatch) Delivery {
	if p == nil {
		return d
	}
	raw, _ := json.Marshal(p)
	next := overlay(d, raw)
	next.Gates, next.CI = d.Gates, d.CI
	return next
}

// ProjectDelivery is a project's delivery settings for its view: built-in ← admin default ← project.
func ProjectDelivery(ctx context.Context, st *store.Store, p store.Project) Delivery {
	return overlay(deliveryDefault(ctx, st), p.Delivery)
}
