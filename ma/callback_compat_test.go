package ma

import (
	"testing"

	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/orm/ormo"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banbot/strat/engine"
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestWebsocketAndPostAPICallbacksQueueRuntimeOrders(t *testing.T) {
	stgy := ws(&config.RunPolicyConfig{})
	job, state := newTestJob(t, stgy, "1h")
	if err := job.Env.OnBar(1_704_067_200_000, 100, 101, 99, 100, 100, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	var processed int
	if err := state.BindOrderProcessor(state, job.Account, func(received *strat.StratJob) ([]*ormo.InOutOrder, []*ormo.InOutOrder, *errs.Error) {
		if received != job || received.Orders().PendingEntries() != 1 {
			t.Fatal("websocket order was not routed to its runtime")
		}
		processed++
		engine.Of(received).DropEntryRequests()
		return nil, nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	sym := job.Ins.Symbol
	engine.Of(job).OnWsTrades(sym, []*banexg.Trade{{Timestamp: job.Env.TimeStart, Price: 100, Amount: 1}})
	engine.Of(job).OnWsDepth(&banexg.OrderBook{Symbol: sym,
		Bids: &banexg.OdBookSide{Price: []float64{99}, Size: []float64{1}},
		Asks: &banexg.OdBookSide{Price: []float64{101}, Size: []float64{1}},
	})
	engine.Of(job).OnWsSeries(job.Ins, &orm.DataSeries{}, &orm.SeriesOHLCV{Ins: job.Ins, Time: job.Env.TimeStart, Close: 100})
	if processed != 1 || job.Orders().PendingEntries() != 0 {
		t.Fatal("websocket order was not processed exactly once")
	}
	job.Strat = PostApi(&config.RunPolicyConfig{})
	if err := job.Strat.OnPostApi(&strat.ApiCaller{}, map[string]interface{}{"action": "openLong"},
		map[string]map[string]*strat.StratJob{job.Account: {"BTC_1h": job}}); err != nil {
		t.Fatal(err)
	}
	if job.Orders().PendingEntries() != 1 {
		t.Fatal("POST API callback did not queue its order")
	}
}
