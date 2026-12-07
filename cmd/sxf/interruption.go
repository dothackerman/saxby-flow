package main

import "context"

const (
	interruptionRequested = "interrupting"
	continuationReady     = "ready"
	continuationPending   = "resuming"
	continuationSubmitted = "submitted"
	legacyInterruption    = "true"
)

type resumeDecision int

const (
	resumeNotInterrupted resumeDecision = iota
	resumeClearOnly
	resumeSend
	resumeInspectPending
	resumeInspectLegacy
	resumeInspectCompleted
	resumeInspectWorking
	resumeInspectUnknown
)

func decideResume(sub terminal, verdictDone bool) resumeDecision {
	switch sub.Labels[labelInterrupted] {
	case "", "false":
		return resumeNotInterrupted
	case continuationSubmitted:
		return resumeClearOnly
	case continuationPending:
		return resumeInspectPending
	case legacyInterruption:
		return resumeInspectLegacy
	case continuationReady:
		if verdictDone {
			return resumeInspectCompleted
		}
		if sub.Status.State == "working" {
			return resumeInspectWorking
		}
		return resumeSend
	default:
		return resumeInspectUnknown
	}
}

func continuationUnderway(sub terminal) bool {
	return sub.Labels[labelInterrupted] == continuationPending
}

func readyLabelValue() string { return continuationReady }

type interruptionRecord struct {
	hc      hcClient
	address string
}

func interruptionOf(hc hcClient, address string) interruptionRecord {
	return interruptionRecord{hc: hc, address: address}
}

func (r interruptionRecord) write(ctx context.Context, value string) error {
	return r.hc.label(ctx, r.address, map[string]string{labelInterrupted: value})
}

func (r interruptionRecord) recordAttempt(ctx context.Context) error {
	if err := r.write(ctx, interruptionRequested); err != nil {
		return r.write(ctx, interruptionRequested)
	}
	return nil
}

func (r interruptionRecord) recordReady(ctx context.Context) error {
	return r.write(ctx, continuationReady)
}

func (r interruptionRecord) recordPending(ctx context.Context) error {
	return r.write(ctx, continuationPending)
}

func (r interruptionRecord) recordSubmitted(ctx context.Context) error {
	return r.write(ctx, continuationSubmitted)
}

func (r interruptionRecord) clear(ctx context.Context) error {
	return r.write(ctx, "")
}
