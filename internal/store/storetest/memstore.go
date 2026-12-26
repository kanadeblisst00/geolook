package storetest

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/kanadeblisst00/geolook/internal/store"
)

type memLockKey struct{}

type MemStore struct {
	mu       sync.RWMutex
	lockMu   sync.Mutex
	slugMu   map[string]*sync.Mutex
	projects map[string]map[string]any
	revs     map[string]map[string][]map[string]any // slug -> kind -> newest-last
	states   map[string]map[string]any              // slug -> state_key -> payload
	pages    map[string][]map[string]any
	samples  map[string]map[string][]map[string]any // slug -> date -> ordered rows
	metrics  map[string]map[string]map[string]any   // slug -> date -> doc
	verify   map[string]map[string]map[string]any   // slug -> stamp -> doc
	history  map[string]map[string]map[string]any   // slug -> date -> doc
	jobs     map[string]memJob
	jobSeq   int64
	settings map[string]string
}

type memJob struct {
	seq  int64
	data map[string]any
}

func NewMemStore() *MemStore {
	return &MemStore{
		slugMu:   make(map[string]*sync.Mutex),
		projects: make(map[string]map[string]any),
		revs:     make(map[string]map[string][]map[string]any),
		states:   make(map[string]map[string]any),
		pages:    make(map[string][]map[string]any),
		samples:  make(map[string]map[string][]map[string]any),
		metrics:  make(map[string]map[string]map[string]any),
		verify:   make(map[string]map[string]map[string]any),
		history:  make(map[string]map[string]map[string]any),
		jobs:     make(map[string]memJob),
		settings: make(map[string]string),
	}
}

func (m *MemStore) Close() error                 { return nil }
func (m *MemStore) Ping(_ context.Context) error { return nil }

func (m *MemStore) WithProjectLock(ctx context.Context, slug string, fn func(ctx context.Context) error) error {
	held, _ := ctx.Value(memLockKey{}).(map[string]bool)
	if held != nil && held[slug] {
		return fn(ctx)
	}
	m.lockMu.Lock()
	sm := m.slugMu[slug]
	if sm == nil {
		sm = &sync.Mutex{}
		m.slugMu[slug] = sm
	}
	m.lockMu.Unlock()

	sm.Lock()
	defer sm.Unlock()

	nextHeld := make(map[string]bool, len(held)+1)
	for k, v := range held {
		nextHeld[k] = v
	}
	nextHeld[slug] = true
	return fn(context.WithValue(ctx, memLockKey{}, nextHeld))
}

func (m *MemStore) Projects() store.ProjectStore   { return &memProjects{m: m} }
func (m *MemStore) States() store.StateStore       { return &memStates{m: m} }
func (m *MemStore) Crawl() store.CrawlStore        { return &memCrawl{m: m} }
func (m *MemStore) Samples() store.SampleStore     { return &memSamples{m: m} }
func (m *MemStore) Snapshots() store.SnapshotStore { return &memSnapshots{m: m} }
func (m *MemStore) Jobs() store.JobStore           { return &memJobs{m: m} }
func (m *MemStore) Settings() store.SettingsStore  { return &memSettings{m: m} }

func mustClone[T any](v T) (T, error) {
	return store.CloneJSON(v)
}

func strVal(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprintf("%v", v))
}

type memProjects struct{ m *MemStore }

func (p *memProjects) List(_ context.Context) ([]map[string]any, error) {
	p.m.mu.RLock()
	defer p.m.mu.RUnlock()
	slugs := make([]string, 0, len(p.m.projects))
	for s := range p.m.projects {
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)
	out := make([]map[string]any, 0, len(slugs))
	for _, s := range slugs {
		cp, err := mustClone(p.m.projects[s])
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

func (p *memProjects) ListSummaries(_ context.Context) ([]store.ProjectSummary, error) {
	p.m.mu.RLock()
	defer p.m.mu.RUnlock()
	slugs := make([]string, 0, len(p.m.projects))
	for s := range p.m.projects {
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)
	out := make([]store.ProjectSummary, 0, len(slugs))
	for _, s := range slugs {
		cfg, err := mustClone(p.m.projects[s])
		if err != nil {
			return nil, err
		}
		brand, _ := cfg["brand"].(map[string]any)
		name := strVal(brand, "name")
		if name == "" {
			name = s
		}
		mkt := strVal(cfg, "market")
		if mkt == "" {
			mkt = "cn"
		}
		aud := map[string]any{}
		if raw, ok := p.m.states[s][store.StateAudit]; ok {
			if am, ok := raw.(map[string]any); ok {
				aud, _ = mustClone(am)
			}
		}
		td := map[string]any{}
		if raw, ok := p.m.states[s][store.StateTasks]; ok {
			if tm, ok := raw.(map[string]any); ok {
				td, _ = mustClone(tm)
			}
		}
		out = append(out, store.ProjectSummary{
			Slug:   s,
			Name:   name,
			Site:   strVal(brand, "site"),
			Market: mkt,
			Config: cfg,
			Audit:  aud,
			Tasks:  td,
		})
	}
	return out, nil
}

func (p *memProjects) Exists(_ context.Context, slug string) (bool, error) {
	p.m.mu.RLock()
	defer p.m.mu.RUnlock()
	_, ok := p.m.projects[slug]
	return ok, nil
}

func (p *memProjects) GetConfig(_ context.Context, slug string) (map[string]any, error) {
	p.m.mu.RLock()
	defer p.m.mu.RUnlock()
	cfg, ok := p.m.projects[slug]
	if !ok {
		return nil, nil
	}
	return mustClone(cfg)
}

func (p *memProjects) SaveConfig(_ context.Context, slug string, cfg map[string]any) error {
	p.m.mu.Lock()
	defer p.m.mu.Unlock()
	if prev, ok := p.m.projects[slug]; ok {
		prevCp, err := mustClone(prev)
		if err != nil {
			return err
		}
		if p.m.revs[slug] == nil {
			p.m.revs[slug] = make(map[string][]map[string]any)
		}
		list := append(p.m.revs[slug][store.RevisionGeo], prevCp)
		if len(list) > 10 {
			list = list[len(list)-10:]
		}
		p.m.revs[slug][store.RevisionGeo] = list
	}
	cp, err := mustClone(cfg)
	if err != nil {
		return err
	}
	if cp == nil {
		cp = map[string]any{}
	}
	p.m.projects[slug] = cp
	return nil
}

func (p *memProjects) ListRevisions(_ context.Context, slug, kind string, limit int) ([]map[string]any, error) {
	p.m.mu.RLock()
	defer p.m.mu.RUnlock()
	if limit <= 0 {
		limit = 10
	}
	list := p.m.revs[slug][kind]
	out := make([]map[string]any, 0, len(list))
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		cp, err := mustClone(list[i])
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

type memStates struct{ m *MemStore }

func (s *memStates) GetState(_ context.Context, slug, key string) (any, bool, error) {
	s.m.mu.RLock()
	defer s.m.mu.RUnlock()
	stMap := s.m.states[slug]
	if stMap == nil {
		return nil, false, nil
	}
	v, ok := stMap[key]
	if !ok {
		return nil, false, nil
	}
	cp, err := mustClone(v)
	if err != nil {
		return nil, false, err
	}
	return cp, true, nil
}

func (s *memStates) SetState(_ context.Context, slug, key string, val any) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if _, ok := s.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	cp, err := mustClone(val)
	if err != nil {
		return err
	}
	if s.m.states[slug] == nil {
		s.m.states[slug] = make(map[string]any)
	}
	s.m.states[slug][key] = cp
	return nil
}

func (s *memStates) SaveTasks(_ context.Context, slug string, data map[string]any) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if _, ok := s.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	if s.m.states[slug] != nil {
		if prev, ok := s.m.states[slug][store.StateTasks]; ok {
			if pm, ok := prev.(map[string]any); ok {
				prevCp, err := mustClone(pm)
				if err != nil {
					return err
				}
				if s.m.revs[slug] == nil {
					s.m.revs[slug] = make(map[string][]map[string]any)
				}
				list := append(s.m.revs[slug][store.RevisionTasks], prevCp)
				if len(list) > 10 {
					list = list[len(list)-10:]
				}
				s.m.revs[slug][store.RevisionTasks] = list
			}
		}
	} else {
		s.m.states[slug] = make(map[string]any)
	}
	if data == nil {
		data = map[string]any{"tasks": []any{}}
	}
	cp, err := mustClone(data)
	if err != nil {
		return err
	}
	s.m.states[slug][store.StateTasks] = cp
	return nil
}

type memCrawl struct{ m *MemStore }

func (c *memCrawl) ReplacePages(_ context.Context, slug string, pages []map[string]any) error {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	if _, ok := c.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	cp := make([]map[string]any, 0, len(pages))
	for _, p := range pages {
		row, err := mustClone(p)
		if err != nil {
			return err
		}
		cp = append(cp, row)
	}
	c.m.pages[slug] = cp
	return nil
}

func (c *memCrawl) ListPages(_ context.Context, slug string) ([]map[string]any, error) {
	c.m.mu.RLock()
	defer c.m.mu.RUnlock()
	src := c.m.pages[slug]
	out := make([]map[string]any, 0, len(src))
	for _, p := range src {
		row, err := mustClone(p)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

type memSamples struct{ m *MemStore }

func (ss *memSamples) AppendSamples(_ context.Context, slug, date string, rows []map[string]any) error {
	ss.m.mu.Lock()
	defer ss.m.mu.Unlock()
	if _, ok := ss.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	if ss.m.samples[slug] == nil {
		ss.m.samples[slug] = make(map[string][]map[string]any)
	}
	for _, r := range rows {
		cp, err := mustClone(r)
		if err != nil {
			return err
		}
		d := date
		if d == "" {
			d = strVal(cp, "date")
		}
		if strVal(cp, "date") == "" && d != "" {
			cp["date"] = d
		}
		ss.m.samples[slug][d] = append(ss.m.samples[slug][d], cp)
	}
	return nil
}

func (ss *memSamples) ReplaceSamplesForDate(_ context.Context, slug, date string, rows []map[string]any) error {
	ss.m.mu.Lock()
	defer ss.m.mu.Unlock()
	if _, ok := ss.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	if ss.m.samples[slug] == nil {
		ss.m.samples[slug] = make(map[string][]map[string]any)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		cp, err := mustClone(r)
		if err != nil {
			return err
		}
		if strVal(cp, "date") == "" && date != "" {
			cp["date"] = date
		}
		out = append(out, cp)
	}
	if len(out) == 0 {
		delete(ss.m.samples[slug], date)
	} else {
		ss.m.samples[slug][date] = out
	}
	return nil
}

func (ss *memSamples) ListSampleDates(_ context.Context, slug string) ([]string, error) {
	ss.m.mu.RLock()
	defer ss.m.mu.RUnlock()
	dm := ss.m.samples[slug]
	dates := make([]string, 0, len(dm))
	for d, rows := range dm {
		if len(rows) > 0 {
			dates = append(dates, d)
		}
	}
	sort.Strings(dates)
	return dates, nil
}

func (ss *memSamples) ListSamplesByDate(_ context.Context, slug, date string) ([]map[string]any, error) {
	ss.m.mu.RLock()
	defer ss.m.mu.RUnlock()
	rows := ss.m.samples[slug][date]
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		cp, err := mustClone(r)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

func (ss *memSamples) FindByKey(_ context.Context, slug, sampleKey string) (string, map[string]any, bool, error) {
	ss.m.mu.RLock()
	defer ss.m.mu.RUnlock()
	dm := ss.m.samples[slug]
	dates := make([]string, 0, len(dm))
	for d := range dm {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	for i := len(dates) - 1; i >= 0; i-- {
		d := dates[i]
		rows := dm[d]
		for j := len(rows) - 1; j >= 0; j-- {
			if store.SampleKey(rows[j]) == sampleKey {
				cp, err := mustClone(rows[j])
				if err != nil {
					return "", nil, false, err
				}
				return d, cp, true, nil
			}
		}
	}
	return "", nil, false, nil
}

func (ss *memSamples) UpdateByKey(_ context.Context, slug, sampleKey string, mutator func(row map[string]any) (deleteRow bool)) (string, bool, error) {
	ss.m.mu.Lock()
	defer ss.m.mu.Unlock()
	dm := ss.m.samples[slug]
	dates := make([]string, 0, len(dm))
	for d := range dm {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	for i := len(dates) - 1; i >= 0; i-- {
		d := dates[i]
		rows := dm[d]
		for j := len(rows) - 1; j >= 0; j-- {
			if store.SampleKey(rows[j]) != sampleKey {
				continue
			}
			cp, err := mustClone(rows[j])
			if err != nil {
				return "", false, err
			}
			if mutator(cp) {
				for dk, drows := range dm {
					kept := drows[:0]
					for _, dr := range drows {
						if store.SampleKey(dr) != sampleKey {
							kept = append(kept, dr)
						}
					}
					if len(kept) == 0 {
						delete(dm, dk)
					} else {
						dm[dk] = kept
					}
				}
			} else {
				cp2, err := mustClone(cp)
				if err != nil {
					return "", false, err
				}
				rows[j] = cp2
			}
			return d, true, nil
		}
	}
	return "", false, nil
}

type memSnapshots struct{ m *MemStore }

func (sn *memSnapshots) UpsertMetrics(_ context.Context, slug, date string, data map[string]any) error {
	sn.m.mu.Lock()
	defer sn.m.mu.Unlock()
	if _, ok := sn.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	cp, err := mustClone(data)
	if err != nil {
		return err
	}
	if sn.m.metrics[slug] == nil {
		sn.m.metrics[slug] = make(map[string]map[string]any)
	}
	sn.m.metrics[slug][date] = cp
	return nil
}

func (sn *memSnapshots) GetMetrics(_ context.Context, slug, date string) (map[string]any, bool, error) {
	sn.m.mu.RLock()
	defer sn.m.mu.RUnlock()
	d, ok := sn.m.metrics[slug][date]
	if !ok {
		return nil, false, nil
	}
	cp, err := mustClone(d)
	return cp, true, err
}

func (sn *memSnapshots) LatestMetrics(_ context.Context, slug string) (string, map[string]any, bool, error) {
	sn.m.mu.RLock()
	defer sn.m.mu.RUnlock()
	dm := sn.m.metrics[slug]
	if len(dm) == 0 {
		return "", nil, false, nil
	}
	var best string
	for d := range dm {
		if d > best {
			best = d
		}
	}
	cp, err := mustClone(dm[best])
	return best, cp, true, err
}

func (sn *memSnapshots) ListMetrics(_ context.Context, slug string) ([]store.DatedDoc, error) {
	return listDated(sn.m, sn.m.metrics[slug])
}

func (sn *memSnapshots) SaveVerify(_ context.Context, slug, stamp string, data map[string]any) error {
	sn.m.mu.Lock()
	defer sn.m.mu.Unlock()
	if _, ok := sn.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	cp, err := mustClone(data)
	if err != nil {
		return err
	}
	if sn.m.verify[slug] == nil {
		sn.m.verify[slug] = make(map[string]map[string]any)
	}
	sn.m.verify[slug][stamp] = cp
	return nil
}

func (sn *memSnapshots) ListVerify(_ context.Context, slug string) ([]store.DatedDoc, error) {
	return listDated(sn.m, sn.m.verify[slug])
}

func (sn *memSnapshots) LatestVerify(_ context.Context, slug string) (string, map[string]any, bool, error) {
	sn.m.mu.RLock()
	defer sn.m.mu.RUnlock()
	dm := sn.m.verify[slug]
	if len(dm) == 0 {
		return "", nil, false, nil
	}
	var best string
	for d := range dm {
		if d > best {
			best = d
		}
	}
	cp, err := mustClone(dm[best])
	return best, cp, true, err
}

func (sn *memSnapshots) UpsertAuditHistory(_ context.Context, slug, date string, data map[string]any) error {
	sn.m.mu.Lock()
	defer sn.m.mu.Unlock()
	if _, ok := sn.m.projects[slug]; !ok {
		return fmt.Errorf("project %q does not exist", slug)
	}
	cp, err := mustClone(data)
	if err != nil {
		return err
	}
	if sn.m.history[slug] == nil {
		sn.m.history[slug] = make(map[string]map[string]any)
	}
	sn.m.history[slug][date] = cp
	return nil
}

func (sn *memSnapshots) ListAuditHistory(_ context.Context, slug string) ([]store.DatedDoc, error) {
	return listDated(sn.m, sn.m.history[slug])
}

func listDated(m *MemStore, dm map[string]map[string]any) ([]store.DatedDoc, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	keys := make([]string, 0, len(dm))
	for k := range dm {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]store.DatedDoc, 0, len(keys))
	for _, k := range keys {
		cp, err := mustClone(dm[k])
		if err != nil {
			return nil, err
		}
		out = append(out, store.DatedDoc{Date: k, Data: cp})
	}
	return out, nil
}

type memJobs struct{ m *MemStore }

func (jb *memJobs) UpsertJob(_ context.Context, job map[string]any) error {
	jb.m.mu.Lock()
	defer jb.m.mu.Unlock()
	id := strVal(job, "id")
	cp, err := mustClone(job)
	if err != nil {
		return err
	}
	jb.m.jobSeq++
	jb.m.jobs[id] = memJob{seq: jb.m.jobSeq, data: cp}
	return nil
}

func (jb *memJobs) GetJob(_ context.Context, id string) (map[string]any, bool, error) {
	jb.m.mu.RLock()
	defer jb.m.mu.RUnlock()
	j, ok := jb.m.jobs[id]
	if !ok {
		return nil, false, nil
	}
	cp, err := mustClone(j.data)
	return cp, true, err
}

func (jb *memJobs) RecentJobs(_ context.Context, slug string, limit int) ([]map[string]any, error) {
	jb.m.mu.RLock()
	defer jb.m.mu.RUnlock()
	if limit <= 0 {
		limit = 12
	}
	list := make([]memJob, 0, len(jb.m.jobs))
	for _, j := range jb.m.jobs {
		if slug != "" && strVal(j.data, "slug") != slug {
			continue
		}
		list = append(list, j)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].seq > list[j].seq
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]map[string]any, 0, len(list))
	for _, j := range list {
		cp, err := mustClone(j.data)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

func (jb *memJobs) ListRunningJobs(_ context.Context) ([]map[string]any, error) {
	jb.m.mu.RLock()
	defer jb.m.mu.RUnlock()
	list := make([]memJob, 0)
	for _, j := range jb.m.jobs {
		if strVal(j.data, "status") == "running" {
			list = append(list, j)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].seq < list[j].seq
	})
	out := make([]map[string]any, 0, len(list))
	for _, j := range list {
		cp, err := mustClone(j.data)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

type memSettings struct{ m *MemStore }

func (st *memSettings) List(_ context.Context) (map[string]string, error) {
	st.m.mu.RLock()
	defer st.m.mu.RUnlock()
	out := make(map[string]string, len(st.m.settings))
	for k, v := range st.m.settings {
		out[k] = v
	}
	return out, nil
}

func (st *memSettings) SeedIfEmpty(_ context.Context, initial map[string]string) (bool, error) {
	st.m.mu.Lock()
	defer st.m.mu.Unlock()
	if len(st.m.settings) > 0 || len(initial) == 0 {
		return false, nil
	}
	seeded := false
	for k, v := range initial {
		if v == "" {
			continue
		}
		st.m.settings[k] = v
		seeded = true
	}
	return seeded, nil
}

func (st *memSettings) SetBatch(_ context.Context, updates map[string]string) error {
	st.m.mu.Lock()
	defer st.m.mu.Unlock()
	for k, v := range updates {
		if v == "" {
			delete(st.m.settings, k)
		} else {
			st.m.settings[k] = v
		}
	}
	return nil
}
