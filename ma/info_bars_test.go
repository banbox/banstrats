package ma

import (
	"testing"

	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/orm/ormo"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banbot/strat/engine"
)

func TestDemoInfoPersistsHigherTimeframeDirection(t *testing.T) {
	stgy := DemoInfo(&config.RunPolicyConfig{})
	job, _ := newTestJob(t, stgy, "15m")
	stgy.OnStartUp(job)

	feedTrend(t, stgy, job, 100, 1)
	if got := job.More.(*Demo2Sta).bigDirt; got != 1 {
		t.Fatalf("bullish higher-timeframe direction = %d, want 1", got)
	}

	job, _ = newTestJob(t, stgy, "15m")
	stgy.OnStartUp(job)
	feedTrend(t, stgy, job, 200, -1)
	if got := job.More.(*Demo2Sta).bigDirt; got != -1 {
		t.Fatalf("bearish higher-timeframe direction = %d, want -1", got)
	}
}

func TestDemoInfoOpensAndClosesWhenTimeframesAgree(t *testing.T) {
	stgy := DemoInfo(&config.RunPolicyConfig{Params: map[string]float64{"smlLen": 3, "bigLen": 10}})
	job, _ := newTestJob(t, stgy, "15m")
	stgy.OnStartUp(job)

	const startMS = int64(1_704_067_200_000)
	feedTrend(t, stgy, job, 100, 1)
	for i := 0; i < 30; i++ {
		feedDemoInfoBar(stgy, job, startMS+int64(i)*900_000, 100-float64(i))
	}
	for i := 0; i < 45; i++ {
		feedDemoInfoBar(stgy, job, startMS+int64(i+30)*900_000, 70+float64(i))
	}
	snap := engine.Of(job).ExecutionSnapshot()
	if job.Orders().PendingEntries() != 1 || len(snap.Entrys) != 1 || snap.Entrys[0].Tag != "open" {
		t.Fatalf("expected one long entry after aligned crossover, got %+v", snap.Entrys)
	}

	engine.Of(job).SetProjectedOrders([]*ormo.InOutOrder{{IOrder: &ormo.IOrder{Short: false}}}, nil)
	for i := 0; i < 45; i++ {
		feedDemoInfoBar(stgy, job, startMS+int64(i+75)*900_000, 115-float64(i))
	}
	snap = engine.Of(job).ExecutionSnapshot()
	if job.Orders().PendingExits() != 1 || len(snap.Exits) != 1 || snap.Exits[0].Tag != "exit" {
		t.Fatalf("expected a close on downward crossover, got %+v", snap.Exits)
	}
}

func feedDemoInfoBar(stgy *strat.TradeStrat, job *strat.StratJob, timeMS int64, price float64) {
	job.Env.OnBar(timeMS, price, price, price, price, 1_000, 0, 0, 0)
	data := setTestData(job, orm.SeriesSourceKline, job.Ins.ID, job.TimeFrame, timeMS, price)
	stgy.OnData(job, &strat.DataEvent{DataFields: data, Role: strat.DataRoleMain, Symbol: job.Ins})
}

func feedTrend(t *testing.T, stgy *strat.TradeStrat, job *strat.StratJob, start, step float64) {
	t.Helper()
	const startMS = int64(1_704_067_200_000)
	for i := 0; i < 60; i++ {
		price := start - float64(i)*step
		if i == 59 {
			price = start + 1_000*step
		}
		data := setTestData(job, orm.SeriesSourceKline, job.Ins.ID, "1h", startMS+int64(i)*3_600_000, price)
		stgy.OnData(job, &strat.DataEvent{DataFields: data, Role: strat.DataRoleInfo, Symbol: job.Ins})
	}
}
