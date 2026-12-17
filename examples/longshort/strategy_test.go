package longshort

import (
	"reflect"
	"testing"

	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banbot/strat/engine"
)

func TestBinanceLongShortStrategyRegistersAndCollectsSubs(t *testing.T) {
	stgy := newStrategy(StrategyKey())
	if stgy == nil {
		t.Fatalf("expected strategy constructor for %s", StrategyKey())
	}
	if stgy.OnDataSubs == nil {
		t.Fatalf("expected OnDataSubs to be defined")
	}
	if stgy.OnData == nil {
		t.Fatalf("expected OnData to be defined")
	}
	if stgy.OnBar != nil {
		t.Fatalf("expected strategy to use OnData/DataHub path only")
	}
	job := &strat.StratJob{
		Strat: stgy,
		Ins:   &orm.Instrument{ID: 77, Scope: "binance", Kind: orm.KindPerp, Symbol: "BTCUSDT"},
	}
	subs := strat.CollectDataSubs(job)
	if len(subs) != 1 {
		t.Fatalf("expected 1 data sub, got %d", len(subs))
	}
	sub := subs[0]
	if sub.Source != SourceName {
		t.Fatalf("expected source %s, got %+v", SourceName, sub)
	}
	if sub.Ins == nil || sub.Ins.ID != job.Ins.ID || sub.Ins.Symbol != job.Ins.Symbol {
		t.Fatalf("expected current symbol subscription, got %+v", sub.Ins)
	}
	if sub.TimeFrame != DefaultTimeframe {
		t.Fatalf("expected timeframe %s, got %s", DefaultTimeframe, sub.TimeFrame)
	}
	if sub.WarmupNum != 2 {
		t.Fatalf("expected warmup 2, got %d", sub.WarmupNum)
	}
}

func TestBinanceLongShortStrategyOnDataAndDataHubProof(t *testing.T) {
	job := newExampleJob(t, "BTCUSDT")
	events := []*orm.DataSeries{
		newLongShortSeries(job.Ins, 1704067200000, 0.61, 0.39, 1.56, true),
		newLongShortSeries(job.Ins, 1704153600000, 0.58, 0.42, 1.38, false),
	}
	for _, evt := range events {
		feedCustom(job, evt)
	}
	state := EnsureStrategyState(job)
	if state.LastError != "" {
		t.Fatalf("expected no strategy error, got %s", state.LastError)
	}
	if state.SeenEvents != 2 {
		t.Fatalf("expected 2 seen events, got %d", state.SeenEvents)
	}
	if state.IgnoredEvents != 0 {
		t.Fatalf("expected 0 ignored events, got %d", state.IgnoredEvents)
	}
	if state.LastSource != SourceName || state.LastSid != job.Ins.ID || state.LastTimeFrame != DefaultTimeframe {
		t.Fatalf("unexpected last routing identity: %+v", state)
	}
	if state.LastLongAccount != 0.58 || state.LastShortAccount != 0.42 || state.LastRatio != 1.38 {
		t.Fatalf("unexpected last event values: %+v", state)
	}
	if state.LatestLongAccount != 0.58 || state.LatestShortAccount != 0.42 || state.LatestRatio != 1.38 {
		t.Fatalf("unexpected latest hub values: %+v", state)
	}
	if state.WindowCount != 2 {
		t.Fatalf("expected window count 2, got %d", state.WindowCount)
	}
	if !reflect.DeepEqual(state.WindowLongAccounts, []float64{0.61, 0.58}) {
		t.Fatalf("unexpected window long accounts: %+v", state.WindowLongAccounts)
	}
	if !reflect.DeepEqual(state.WindowShortAccounts, []float64{0.39, 0.42}) {
		t.Fatalf("unexpected window short accounts: %+v", state.WindowShortAccounts)
	}
	if !reflect.DeepEqual(state.WindowWarmups, []bool{true, false}) {
		t.Fatalf("unexpected window warmup flags: %+v", state.WindowWarmups)
	}
	if state.LastEventWarmUp {
		t.Fatalf("expected last event to be live, got warmup")
	}
	if state.LastJobWarmUp || job.IsWarmUp() {
		t.Fatalf("expected job warmup cleared after live event: state=%v job=%v", state.LastJobWarmUp, job.IsWarmUp())
	}
	latest := job.DataHub.Get(DefaultTimeframe, SourceName, job.Ins.ID)
	if latest == nil {
		t.Fatalf("expected processed source fields")
	}
	if got := latest.Float64(FieldLongAccount); got != 0.58 {
		t.Fatalf("expected latest longAccount 0.58, got %v", got)
	}
	if got := latest.Float64(FieldShortAccount); got != 0.42 {
		t.Fatalf("expected latest shortAccount 0.42, got %v", got)
	}
	if ratio := latest.Series(FieldRatio); ratio == nil || ratio.Len() != 2 || ratio.Get(1) != 1.56 {
		t.Fatalf("expected source-scoped ratio series, got %+v", ratio)
	}
}

func TestBinanceLongShortStrategyIgnoresUnrelatedSource(t *testing.T) {
	job := newExampleJob(t, "BTCUSDT")
	evt := newLongShortSeries(job.Ins, 1704067200000, 0.51, 0.49, 1.04, false)
	evt.Source = "other_source"
	job.Strat.OnData(job, &strat.DataEvent{DataFields: setData(job, evt), Role: strat.DataRoleCustom, Symbol: job.Ins})
	state := EnsureStrategyState(job)
	if state.IgnoredEvents != 1 {
		t.Fatalf("expected ignored event count 1, got %d", state.IgnoredEvents)
	}
	if state.SeenEvents != 0 {
		t.Fatalf("expected no seen events, got %d", state.SeenEvents)
	}
	if state.LastError != "" {
		t.Fatalf("expected unrelated source to be ignored without error, got %s", state.LastError)
	}
}

func TestBinanceLongShortStrategyReportsNilDataFields(t *testing.T) {
	job := newExampleJob(t, "BTCUSDT")
	job.Strat.OnData(job, &strat.DataEvent{Role: strat.DataRoleCustom, Symbol: job.Ins})
	state := EnsureStrategyState(job)
	if state.LastError != "data fields are nil" {
		t.Fatalf("expected nil data fields error, got %s", state.LastError)
	}
}

func TestBinanceLongShortStrategyReportsMalformedValues(t *testing.T) {
	job := newExampleJob(t, "BTCUSDT")
	evt := newLongShortSeries(job.Ins, 1704067200000, 0.5, 0.5, 1.0, false)
	evt.Values = map[string]any{FieldShortAccount: 0.5, FieldRatio: 1.0}
	job.Strat.OnData(job, &strat.DataEvent{DataFields: setData(job, evt), Role: strat.DataRoleCustom, Symbol: job.Ins})
	state := EnsureStrategyState(job)
	if state.LastError != "invalid data field "+FieldLongAccount+" for source="+SourceName+" sid=77 tf="+DefaultTimeframe+": field is missing" {
		t.Fatalf("expected malformed longAccount error, got %s", state.LastError)
	}
	if state.SeenEvents != 0 {
		t.Fatalf("expected malformed event to prevent strategy success, got %d", state.SeenEvents)
	}
}

func TestBinanceLongShortDataHubWindowBoundedAndLatestReadable(t *testing.T) {
	job := newExampleJob(t, "BTCUSDT")
	job.DataHub = strat.NewDataHub(2)
	events := []*orm.DataSeries{
		newLongShortSeries(job.Ins, 1704067200000, 0.60, 0.40, 1.50, true),
		newLongShortSeries(job.Ins, 1704153600000, 0.57, 0.43, 1.33, false),
		newLongShortSeries(job.Ins, 1704240000000, 0.55, 0.45, 1.22, false),
	}
	for _, evt := range events {
		feedCustom(job, evt)
	}
	state := EnsureStrategyState(job)
	if state.LastError != "" {
		t.Fatalf("expected no strategy error, got %s", state.LastError)
	}
	if state.WindowCount != 2 {
		t.Fatalf("expected bounded window count 2, got %d", state.WindowCount)
	}
	if !reflect.DeepEqual(state.WindowLongAccounts, []float64{0.57, 0.55}) {
		t.Fatalf("unexpected bounded longAccount window: %+v", state.WindowLongAccounts)
	}
	if !reflect.DeepEqual(state.WindowWarmups, []bool{false, false}) {
		t.Fatalf("unexpected bounded warmups: %+v", state.WindowWarmups)
	}
	latest := job.DataHub.Get(DefaultTimeframe, SourceName, job.Ins.ID)
	if latest == nil || latest.TimeMS != 1704240000000 {
		t.Fatalf("unexpected latest after bounded window test: %+v", latest)
	}
	if got := latest.Float64(FieldLongAccount); got != 0.55 {
		t.Fatalf("expected latest longAccount 0.55, got %v", got)
	}
	if series := latest.Series(FieldLongAccount); series == nil || !reflect.DeepEqual(collectSeriesFloat(series), []float64{0.57, 0.55}) {
		t.Fatalf("unexpected bounded source series: %+v", series)
	}
}

func TestBinanceLongShortDataHubIgnoresLegacyKlineEntriesWithSameSidAndTf(t *testing.T) {
	job := newExampleJob(t, "BTCUSDT")
	job.DataHub = strat.NewDataHub(4)
	longShortWarmup := newLongShortSeries(job.Ins, 1704067200000, 0.61, 0.39, 1.56, true)
	legacyKline := &orm.DataSeries{
		Source:    "kline",
		Sid:       job.Ins.ID,
		Ins:       job.Ins,
		TimeMS:    1704153600000,
		EndMS:     1704240000000,
		TimeFrame: DefaultTimeframe,
		Closed:    true,
		Values: map[string]any{
			"open":   1.0,
			"high":   2.0,
			"low":    0.5,
			"close":  1.5,
			"volume": 12.0,
		},
	}
	longShortLive := newLongShortSeries(job.Ins, 1704240000000, 0.58, 0.42, 1.38, false)

	feedCustom(job, longShortWarmup)
	setData(job, legacyKline)
	feedCustom(job, longShortLive)

	state := EnsureStrategyState(job)
	if state.LastError != "" {
		t.Fatalf("expected no strategy error after mixed-source hub history, got %s", state.LastError)
	}
	if state.SeenEvents != 2 || state.IgnoredEvents != 0 {
		t.Fatalf("expected only longshort events to count as seen, got %+v", state)
	}
	if !reflect.DeepEqual(state.WindowLongAccounts, []float64{0.61, 0.58}) {
		t.Fatalf("expected strategy window to ignore legacy kline values, got %+v", state.WindowLongAccounts)
	}
	if !reflect.DeepEqual(state.WindowWarmups, []bool{true, false}) {
		t.Fatalf("expected strategy warmup window to remain source-scoped, got %+v", state.WindowWarmups)
	}
	if got := job.DataHub.Get(DefaultTimeframe, "kline", job.Ins.ID); got == nil || got.TimeMS != legacyKline.TimeMS {
		t.Fatalf("expected legacy kline fields preserved separately, got %+v", got)
	}
	if got := job.DataHub.Get(DefaultTimeframe, SourceName, job.Ins.ID); got == nil || got.TimeMS != longShortLive.TimeMS {
		t.Fatalf("expected longshort fields preserved separately, got %+v", got)
	}
}

func newExampleJob(t *testing.T, symbol string) *strat.StratJob {
	t.Helper()
	stgy := newStrategy(StrategyKey())
	if stgy == nil {
		t.Fatalf("expected strategy instance")
	}
	job := &strat.StratJob{
		Strat:     stgy,
		DataHub:   strat.NewDataHub(),
		Ins:       &orm.Instrument{ID: 77, Scope: "binance", Kind: orm.KindPerp, Symbol: symbol},
		Account:   config.DefAcc,
		TimeFrame: DefaultTimeframe,
	}
	EnsureStrategyState(job)
	return job
}

func newLongShortSeries(exs *orm.Instrument, timeMS int64, longAccount, shortAccount, ratio float64, warmup bool) *orm.DataSeries {
	return &orm.DataSeries{
		Source:    SourceName,
		Sid:       exs.ID,
		Ins:       exs,
		TimeMS:    timeMS,
		EndMS:     timeMS + 86400000,
		TimeFrame: DefaultTimeframe,
		Closed:    true,
		IsWarmUp:  warmup,
		Values: map[string]any{
			FieldLongAccount:  longAccount,
			FieldShortAccount: shortAccount,
			FieldRatio:        ratio,
		},
	}
}

func newStrategy(name string) *strat.TradeStrat {
	factory, ok := strat.GetStrategyFactory(name)
	if !ok {
		return nil
	}
	return factory(&config.RunPolicyConfig{Name: name})
}

// setData feeds one event into the job's data hub the way the runtime does before delivering it.
func setData(job *strat.StratJob, evt *orm.DataSeries) *strat.DataFields {
	return engine.Of(job).Eng().SetData(evt)
}

// feedCustom mimics the runtime path of a custom (non-kline) event: warm-up flag, hub update, OnData.
func feedCustom(job *strat.StratJob, evt *orm.DataSeries) {
	engine.Of(job).SetWarmUp(evt.IsWarmUp)
	fields := setData(job, evt)
	job.Strat.OnData(job, &strat.DataEvent{DataFields: fields, Role: strat.DataRoleCustom, Symbol: job.Ins})
}
