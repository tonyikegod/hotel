package report

import "time"

// Rule is an explicit, property-approved threshold. No notifications or
// financial changes follow from a flag. References must be opaque IDs.
type Rule struct {
	Property, Kind, Version, Severity string
	ThresholdKobo                     int64
}

type Evidence struct {
	Property, Kind, Source, Revision, ObservedAt string
	MagnitudeKobo                                int64
}

// The composite key is stable on replay. Store the original evidence with
// the key and reject payload conflicts before appending review decisions.
type Key struct {
	Property, Kind, Version, Source, Revision string
}

type Finding struct {
	Key
	Evidence Evidence
	Rule     Rule
}

func Evaluate(rule Rule, e Evidence) (*Finding, error) {
	if rule.Property == "" || rule.Property != e.Property || rule.Kind != e.Kind {
		return nil, ErrScope
	}
	switch rule.Kind {
	case "writeoff", "shortage", "stock-adjustment":
	default:
		return nil, ErrSource
	}
	if _, err := time.Parse(time.RFC3339, e.ObservedAt); err != nil || rule.Version == "" || rule.Severity == "" || e.Source == "" || e.Revision == "" {
		return nil, ErrSource
	}
	if rule.ThresholdKobo <= 0 || e.MagnitudeKobo < 0 {
		return nil, ErrAmount
	}
	if e.MagnitudeKobo < rule.ThresholdKobo {
		return nil, nil
	}
	key := Key{rule.Property, rule.Kind, rule.Version, e.Source, e.Revision}
	return &Finding{key, e, rule}, nil
}

type Decision struct {
	Key
	Reviewer, At, Action, Reason string
	Version                      int
}

// History must already be scoped and authorized. Copy before appending so
// callers can retain the prior review snapshot unchanged.
func (f Finding) Review(history []Decision, next Decision) ([]Decision, error) {
	last := f.Evidence.ObservedAt
	open := true
	for i := 0; i <= len(history); i++ {
		d := next
		if i < len(history) {
			d = history[i]
		}
		if d.Key != f.Key || d.Version != i+1 {
			return nil, ErrVersion
		}
		before, err := time.Parse(time.RFC3339, last)
		at, parseErr := time.Parse(time.RFC3339, d.At)
		if err != nil || parseErr != nil || at.Before(before) || d.Reviewer == "" || d.Reason == "" {
			return nil, ErrSource
		}
		if open && d.Action != "dismiss" && d.Action != "confirm" || !open && d.Action != "reopen" {
			return nil, ErrVersion
		}
		last, open = d.At, !open
	}
	return append(history[:len(history):len(history)], next), nil
}
