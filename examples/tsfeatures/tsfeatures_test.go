package tsfeatures

import (
	"math"
	"testing"
	"time"

	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/core"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/orm/catalog"
	"github.com/banbox/banbot/rtenv"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banbot/strat/engine"
	ta "github.com/banbox/banta"
)

var allNames = []string{RiskSizingName, BracketName, OpeningRangeName, CalendarDCAName, DerivFilterName, BatchRebalanceName}

func makeStrat(t *testing.T, name string, params ...map[string]float64) *strat.TradeStrat {
	t.Helper()
	pol := &config.RunPolicyConfig{}
	if len(params) > 0 {
		pol.Params = params[0]
	}
	factory, ok := strat.GetStrategyFactory("tsfeatures:" + name)
	if !ok {
		t.Fatalf("strategy tsfeatures:%s is not registered", name)
	}
	st := factory(pol)
	if st == nil {
		t.Fatalf("factory of %s returned nil", name)
	}
	return st
}

// newState builds a runtime state without a database: stake and volume limits come from its config, and
// Enter/Exit only queue requests on the jobs bound to it.
func newState(t *testing.T) (*engine.State, *core.State) {
	t.Helper()
	coreState, cerr := core.NewState(nil)
	if cerr != nil {
		t.Fatal(cerr)
	}
	cfg := &config.Config{BaseCurrency: "USDT", StakeAmount: 100, OpenVolRate: 1000,
		WalletAmounts: map[string]float64{"USDT": 10000}, Accounts: map[string]*config.AccountConfig{config.DefAcc: {}}}
	state := engine.NewStateWithEnv(&rtenv.Env{Core: coreState, Config: config.WrapSpec(cfg, ""), Symbols: catalog.NewCatalog()})
	return state, coreState
}

// newJob builds a job bound to a fresh runtime state.
func newJob(t *testing.T, st *strat.TradeStrat, symbol, tf string) *strat.StratJob {
	t.Helper()
	state, coreState := newState(t)
	return newJobIn(t, st, symbol, tf, state, coreState)
}

func newJobIn(t *testing.T, st *strat.TradeStrat, symbol, tf string, state *engine.State, coreState *core.State) *strat.StratJob {
	t.Helper()
	env, err := ta.NewBarEnv("binance", "linear", symbol, tf)
	if err != nil {
		t.Fatal(err)
	}
	job := &strat.StratJob{Strat: st, Env: env, TimeFrame: tf, Account: config.DefAcc,
		DataHub: strat.NewDataHub(),
		Ins:     &orm.Instrument{ID: 1, Scope: "binance", Kind: orm.KindPerp, Symbol: symbol}}
	engine.Of(job).BindRuntimeState(state, coreState, nil)
	if st.OnStartUp != nil {
		st.OnStartUp(job)
	}
	return job
}

// entrys lists the queued entry requests of a job.
func entrys(job *strat.StratJob) []*strat.EnterReq { return engine.Of(job).ExecutionSnapshot().Entrys }

// feed appends one closed bar and runs the main callback, like the framework does.
func feed(t *testing.T, job *strat.StratJob, startMS, tfMS int64, o, h, l, c float64) {
	t.Helper()
	engine.Of(job).DropEntryRequests()
	job.Env.OnBar2(startMS, startMS+tfMS, o, h, l, c, 100, c*100, 50, 10)
	job.Strat.OnData(job, &strat.DataEvent{DataFields: &strat.DataFields{}, Role: strat.DataRoleMain, Symbol: job.Ins})
}

func utc(y int, m time.Month, d, h, min int) int64 {
	return time.Date(y, m, d, h, min, 0, 0, time.UTC).UnixMilli()
}

func TestAllStrategiesRegisteredWithCallbacks(t *testing.T) {
	for _, name := range allNames {
		st := makeStrat(t, name)
		if st.OnData == nil || st.WarmupNum <= 0 {
			t.Errorf("%s: OnData and WarmupNum must be set", name)
		}
		if st.OnBar != nil {
			t.Errorf("%s: OnBar cannot be combined with OnData", name)
		}
		if name != BracketName && st.OnStartUp == nil {
			t.Errorf("%s: per-symbol state must be created in OnStartUp", name)
		}
	}
	if st := makeStrat(t, BatchRebalanceName); st.OnBatchJobs == nil {
		t.Error("batch_rebalance needs OnBatchJobs")
	}
	if st := makeStrat(t, DerivFilterName); st.OnDataSubs == nil {
		t.Error("deriv_filter needs OnDataSubs")
	}
}

func TestDerivFilterSubscribesBuiltinSources(t *testing.T) {
	st := makeStrat(t, DerivFilterName)
	subs := st.OnDataSubs(newJob(t, st, "BTC/USDT:USDT", "1h"))
	want := map[string]bool{orm.SeriesSourceFundingRate: false, orm.SeriesSourceOpenInterest: false, orm.SeriesSourcePremiumKline: false}
	for _, sub := range subs {
		if _, ok := want[sub.Source]; !ok || sub.Ins != nil || sub.WarmupNum <= 0 {
			t.Fatalf("unexpected sub %+v", sub)
		}
		want[sub.Source] = true
	}
	for src, seen := range want {
		if !seen {
			t.Errorf("missing built-in source %s", src)
		}
	}
	// No reading yet: breakouts must stay blocked even on a clear breakout.
	job := newJob(t, st, "BTC/USDT:USDT", "1h")
	ms := utc(2024, 1, 1, 0, 0)
	for i := 0; i < 80; i++ {
		feed(t, job, ms+int64(i)*3_600_000, 3_600_000, 100, 101, 99, 100+float64(i)*0.5)
	}
	if engine.Of(job).PendingEntryCount() != 0 {
		t.Fatal("entry queued without derivatives readings")
	}
	if st := job.More.(*derivState); !math.IsNaN(st.funding) {
		t.Fatal("funding should start as NaN")
	}
}

func TestCalendarDCAFiresOncePerMonthInSeason(t *testing.T) {
	st := makeStrat(t, CalendarDCAName)
	job := newJob(t, st, "BTC/USDT:USDT", "1d")
	day := int64(86_400_000)
	start := utc(2024, time.November, 28, 0, 0)
	var entries []string
	for i := 0; i < 8; i++ { // Nov 28 .. Dec 5
		feed(t, job, start+int64(i)*day, day, 100, 101, 99, 100)
		for _, req := range entrys(job) {
			entries = append(entries, time.UnixMilli(start+int64(i)*day).UTC().Format("01-02")+":"+req.Tag)
		}
	}
	if len(entries) != 1 || entries[0] != "12-01:monthly_dca" {
		t.Fatalf("expected a single DCA on 12-01, got %v", entries)
	}
	// Out of season (May): no new installment.
	job = newJob(t, st, "BTC/USDT:USDT", "1d")
	start = utc(2024, time.April, 29, 0, 0)
	for i := 0; i < 5; i++ {
		feed(t, job, start+int64(i)*day, day, 100, 101, 99, 100)
		if engine.Of(job).PendingEntryCount() != 0 {
			t.Fatalf("unexpected entry on day %d out of season", i)
		}
	}
}

func TestOpeningRangeBreakoutAfterRangeIsComplete(t *testing.T) {
	st := makeStrat(t, OpeningRangeName)
	job := newJob(t, st, "BTC/USDT:USDT", "5m")
	tf := int64(300_000)
	open := utc(2024, time.March, 5, 13, 30)
	// 13:30-14:00 forms the range 99..101; a close above it inside the range must not trade.
	for i := 0; i < 6; i++ {
		feed(t, job, open+int64(i)*tf, tf, 100, 101, 99, 100)
		if engine.Of(job).PendingEntryCount() != 0 {
			t.Fatal("entry inside the opening range (lookahead)")
		}
	}
	feed(t, job, open+6*tf, tf, 100, 103, 100, 102.5)
	if len(entrys(job)) != 1 || entrys(job)[0].Tag != "orb_long" {
		t.Fatalf("expected orb_long, got %+v", entrys(job))
	}
	if req := entrys(job)[0]; req.StopLoss != 100 || req.RiskRate <= 0 || req.LegalCost <= 0 || req.TakeProfit != 106.5 {
		t.Fatalf("unexpected bracket %+v", req)
	}
}

func TestBracketArmsOCOStopLimitEntries(t *testing.T) {
	st := makeStrat(t, BracketName)
	job := newJob(t, st, "BTC/USDT:USDT", "1h")
	ms := utc(2024, 1, 1, 0, 0)
	for i := 0; i < 80; i++ {
		feed(t, job, ms+int64(i)*3_600_000, 3_600_000, 100, 101+float64(i%3), 99, 100)
	}
	if len(entrys(job)) != 2 {
		t.Fatalf("expected a long and a short entry, got %d", len(entrys(job)))
	}
	for _, req := range entrys(job) {
		if req.OCOGroup == "" || req.OCOGroup != entrys(job)[0].OCOGroup || req.Stop <= 0 || req.Limit <= 0 {
			t.Fatalf("bad stop-limit/OCO fields: %+v", req)
		}
		sum := 0.0
		for _, tp := range req.TakeProfits {
			sum += tp.ExitRate
		}
		if len(req.TakeProfits) != 2 || sum > 1 || req.CallbackPct < 0.05 || req.CallbackPct > 50 {
			t.Fatalf("bad ladder/trailing fields: %+v", req)
		}
	}
	if !entrys(job)[0].Short && entrys(job)[1].Short == entrys(job)[0].Short {
		t.Fatal("OCO pair must contain both directions")
	}
}

func TestRiskSizingQueuesRiskRateEntryOnCross(t *testing.T) {
	st := makeStrat(t, RiskSizingName)
	job := newJob(t, st, "BTC/USDT:USDT", "1h")
	ms := utc(2024, 1, 1, 0, 0)
	var got *strat.EnterReq
	for i := 0; i < 200 && got == nil; i++ {
		px := 200 - float64(i) // falling market, then a sharp rebound
		if i >= 100 {
			px = 100 + float64(i-100)*3
		}
		feed(t, job, ms+int64(i)*3_600_000, 3_600_000, px, px+1, px-1, px)
		for _, req := range entrys(job) {
			if req.Tag == "ema_long" {
				got = req
			}
		}
	}
	if got == nil {
		t.Fatal("no ema_long entry on the golden cross")
	}
	// Enter resolved StopLossVal into a stop price and derived LegalCost from the risk budget.
	if got.RiskRate != 0.01 || got.StopLoss <= 0 || got.LegalCost <= 0 {
		t.Fatalf("RiskRate sizing was not resolved: %+v", got)
	}
}

func TestBatchRebalanceLongsStrongestShortsWeakest(t *testing.T) {
	st := makeStrat(t, BatchRebalanceName, map[string]float64{"basket": 1}) // one symbol per side
	symbols := []string{"AAA/USDT:USDT", "BBB/USDT:USDT", "CCC/USDT:USDT", "DDD/USDT:USDT"}
	slope := []float64{0.8, 0.2, -0.2, -0.8}
	jobs := make([]*strat.StratJob, len(symbols))
	for i, sym := range symbols {
		jobs[i] = newJob(t, st, sym, "1d")
		jobs[i].Ins.ID = int32(i + 1) // RebalanceBatchWeights keys target weights by sid
	}
	day := int64(86_400_000)
	start := utc(2024, time.January, 1, 0, 0) // Monday
	for d := 0; d < 100; d++ {
		for i, job := range jobs {
			px := 100 + slope[i]*float64(d) + math.Sin(float64(d))
			feed(t, job, start+int64(d)*day, day, px, px+1, px-1, px)
		}
		if d >= 63 && jobs[0].More.(*rebState).newWeek {
			st.OnBatchJobs(jobs)
			break
		}
	}
	dirs := map[string]bool{}
	for _, job := range jobs {
		for _, req := range entrys(job) {
			dirs[job.Ins.Symbol] = req.Short
		}
	}
	if len(dirs) != 2 {
		t.Fatalf("expected one long and one short, got %v", dirs)
	}
	if short, ok := dirs[symbols[0]]; !ok || short {
		t.Errorf("strongest symbol should be long: %v", dirs)
	}
	if short, ok := dirs[symbols[3]]; !ok || !short {
		t.Errorf("weakest symbol should be short: %v", dirs)
	}
}

func TestRiskSizingDrawdownGuardBlocksEntries(t *testing.T) {
	st := makeStrat(t, RiskSizingName)
	job := newJob(t, st, "BTC/USDT:USDT", "1h")
	state, coreState := newState(t)
	// Equity 85 against a peak of 100: 15% drawdown, above the default 10% pause level.
	if err := state.BindAccountMetrics(state, config.DefAcc, func(string) strat.AccountMetrics {
		return strat.AccountMetrics{Equity: 85, Available: 85, Peak: 100, Valid: true}
	}); err != nil {
		t.Fatal(err)
	}
	job = newJobIn(t, st, "BTC/USDT:USDT", "1h", state, coreState)
	if dd := job.Wallet().Drawdown(); math.Abs(dd-0.15) > 1e-9 {
		t.Fatalf("AccountDrawdown = %v, want 0.15", dd)
	}
	ms := utc(2024, 1, 1, 0, 0)
	for i := 0; i < 200; i++ {
		px := 200 - float64(i)
		if i >= 100 {
			px = 100 + float64(i-100)*3
		}
		feed(t, job, ms+int64(i)*3_600_000, 3_600_000, px, px+1, px-1, px)
		for _, req := range entrys(job) {
			if req.Tag == "ema_long" || req.Tag == "ema_short" {
				t.Fatalf("entry %s queued during the drawdown pause", req.Tag)
			}
		}
	}
	if !job.More.(*riskState).paused {
		t.Fatal("guard should be paused")
	}
}
