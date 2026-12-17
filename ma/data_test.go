package ma

import (
	"testing"

	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/core"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/orm/catalog"
	"github.com/banbox/banbot/rtenv"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banbot/strat/engine"
	ta "github.com/banbox/banta"
)

func TestStrategiesUseOnDataOnly(t *testing.T) {
	factories := map[string]strat.FuncMakeStrat{
		"demo": Demo, "demo_er": DemoER, "demo2": DemoInfo, "demo_batch": BatchDemo,
		"dca": DCA, "openClose": openClose, "demo_exit": CustomExitDemo,
		"edit_pairs": editPairs, "trail_stop": TrailStop, "postApi": PostApi,
		"ws": ws, "stoploss": stoploss, "takeprofit": takeprofit,
		"draw_down": DrawDown, "ta_undo": taUndo,
	}
	for name, factory := range factories {
		t.Run(name, func(t *testing.T) {
			stgy := factory(&config.RunPolicyConfig{})
			if stgy.OnData == nil {
				t.Fatal("strategy has no OnData")
			}
		})
	}
}

func setTestData(job *strat.StratJob, source string, sid int32, tf string, timeMS int64, price float64) *strat.DataFields {
	return engine.Of(job).Eng().SetData(&orm.DataSeries{
		Source: source, Sid: sid, TimeFrame: tf, TimeMS: timeMS, EndMS: timeMS + 1, Closed: true,
		Values: map[string]any{
			"open": price, "high": price, "low": price, "close": price, "volume": 1.0,
		},
	})
}

// newTestJob binds a job of the strategy to a fresh engine State with a 100 stake and returns it with its state.
func newTestJob(t *testing.T, stgy *strat.TradeStrat, tf string) (*strat.StratJob, *engine.State) {
	t.Helper()
	ins := &orm.Instrument{ID: 1, Scope: "binance", Kind: orm.KindPerp, Symbol: "BTC/USDT:USDT", Base: "BTC", Quote: "USDT", Settle: "USDT"}
	env, err := ta.NewBarEnv("binance", "linear", ins.Symbol, tf)
	if err != nil {
		t.Fatal(err)
	}
	coreState, cerr := core.NewState(nil)
	if cerr != nil {
		t.Fatal(cerr)
	}
	cfg := &config.Config{BaseCurrency: "USDT", StakeAmount: 100, WalletAmounts: map[string]float64{"USDT": 10000},
		Accounts: map[string]*config.AccountConfig{"default": {}}}
	state := engine.NewStateWithEnv(&rtenv.Env{Core: coreState, Config: config.WrapSpec(cfg, ""), Symbols: catalog.NewCatalog()})
	job := &strat.StratJob{Strat: stgy, Env: env, Ins: ins, TimeFrame: tf, Account: "default", DataHub: strat.NewDataHub()}
	engine.Of(job).BindRuntimeState(state, coreState, nil)
	return job, state
}
