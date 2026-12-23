package main

import (
	"cmp"
	"context"
	"fmt"
)

type runCoreSelection struct {
	root      string
	inv       invocation
	records   issueRunRecords
	dedicated bool
	recorded  *checkoutCore
}

func selectRunCore(root string, inv invocation, records issueRunRecords) (runCoreSelection, error) {
	s := runCoreSelection{root: root, inv: inv, records: records}
	if record := records.requested; inv.Resume && record != nil {
		s.dedicated = record.HerdrCore != nil
		s.recorded = cmp.Or(record.HerdrCore, record.SharedCore)
		return s, nil
	}
	var err error
	s.dedicated, err = dedicatedCoreConfigured(root)
	return s, err
}

func (s runCoreSelection) usesShellCore() bool {
	return !s.dedicated && s.recorded == nil
}

func (s runCoreSelection) checkShellCore(ctx context.Context, hc hcClient) error {
	if !s.usesShellCore() {
		return nil
	}
	return s.checkSelectedAgents(ctx, hc)
}

func (s runCoreSelection) checkSelectedAgents(ctx context.Context, hc hcClient) error {
	if err := s.records.checkAgents(ctx, hc, s.root, s.inv); err != nil {
		return err
	}
	if s.inv.Resume && s.records.requested != nil && s.recorded == nil {
		return s.records.requested.verifyLegacyCore(ctx, hc, s.inv)
	}
	return nil
}

type runCoreConnection struct {
	client         hcClient
	parentTerminal string
	dedicated      *checkoutCore
	shared         *checkoutCore
	release        func()
}

func (s runCoreSelection) connect(ctx context.Context, hc hcClient, names []string, out *terminalOutput) (runCoreConnection, error) {
	conn := runCoreConnection{client: hc, release: func() {}}
	if s.dedicated {
		core, release, err := selectCheckoutCore(ctx, s.root, s.recorded, names, out)
		if err != nil {
			if s.recorded != nil {
				err = fmt.Errorf("%w\nInspect the run record %s", err, recordPath(s.root, s.inv))
			}
			return conn, err
		}
		conn.dedicated, conn.release = core, release
		conn.client = core.client(names)
	} else if s.recorded != nil {
		conn.shared = s.recorded
		conn.client, conn.parentTerminal = conn.shared.sharedClient(hc)
		if err := conn.shared.verifyShared(ctx, conn.client); err != nil {
			return conn, fmt.Errorf("%w\nInspect the run record %s", err, recordPath(s.root, s.inv))
		}
	}
	if err := s.checkSelectedAgents(ctx, conn.client); err != nil {
		conn.release()
		return conn, err
	}
	if s.usesShellCore() {
		core, err := sharedRunCore(ctx, hc)
		if err != nil {
			return conn, err
		}
		conn.shared = core
		conn.client, conn.parentTerminal = core.sharedClient(hc)
	}
	return conn, nil
}
