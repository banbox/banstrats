package rpc_ai

import (
	"context"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/core"
	"github.com/banbox/banbot/data/feaserver"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/orm/catalog"
	"github.com/banbox/banbot/orm/ormo"
	"github.com/banbox/banbot/rtenv"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banbot/strat/engine"
	ta "github.com/banbox/banta"
	"google.golang.org/grpc"
)

type aiInferTestServer struct {
	feaserver.UnimplementedAInferServer

	mu          sync.Mutex
	predictions [][]float64
	requests    []*feaserver.ArrMap
	delay       bool
	hadDeadline bool
}

func (s *aiInferTestServer) Trend(ctx context.Context, req *feaserver.ArrMap) (*feaserver.ArrMap, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	_, s.hadDeadline = ctx.Deadline()
	delay := s.delay
	var preds []float64
	if len(s.predictions) > 0 {
		preds = append([]float64(nil), s.predictions[0]...)
		s.predictions = s.predictions[1:]
	}
	s.mu.Unlock()

	if delay {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &feaserver.ArrMap{Mats: map[string]*feaserver.NumArr{
		"pred": {Data: preds, Shape: []int32{int32(len(preds))}},
	}}, nil
}

func (s *aiInferTestServer) snapshot() ([]*feaserver.ArrMap, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*feaserver.ArrMap(nil), s.requests...), s.hadDeadline
}

func startAIInferTestServer(t *testing.T, server *aiInferTestServer) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcServer := grpc.NewServer()
	feaserver.RegisterAInferServer(grpcServer, server)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(func() { grpcServer.Stop() })
	return lis.Addr().String()
}

func newAITradeTestJob(t *testing.T, stgy *strat.TradeStrat) *strat.StratJob {
	t.Helper()
	small, err := ta.NewBarEnv("binance", "linear", "BTC/USDT:USDT", "15m")
	if err != nil {
		t.Fatalf("new primary bar env: %v", err)
	}
	ins := &orm.Instrument{ID: 1, Scope: "binance", Symbol: "BTC/USDT:USDT", Base: "BTC", Quote: "USDT",
		Settle: "USDT", Kind: orm.KindPerp}
	coreState, cerr := core.NewState(nil)
	if cerr != nil {
		t.Fatal(cerr)
	}
	cfg := &config.Config{BaseCurrency: "USDT", StakeAmount: 100, OpenVolRate: 1,
		WalletAmounts: map[string]float64{"USDT": 10000}, Accounts: map[string]*config.AccountConfig{"default": {}}}
	state := engine.NewStateWithEnv(&rtenv.Env{Core: coreState, Config: config.WrapSpec(cfg, ""), Symbols: catalog.NewCatalog()})
	job := &strat.StratJob{Strat: stgy, Env: small, Ins: ins, TimeFrame: "15m", Account: "default", DataHub: strat.NewDataHub()}
	engine.Of(job).BindRuntimeState(state, coreState, nil)
	stgy.OnStartUp(job)
	const startMS = int64(1704067200000)
	for i := 0; i < 360; i++ {
		base := 100 + float64(i)*0.05
		smallMS := startMS + int64(i)*15*60*1000
		bigMS := startMS + int64(i)*60*60*1000
		small.OnBar(smallMS, base-0.2, base+0.8, base-0.7, base, 1000, 0, 0, 0)
		stgy.OnData(job, setAIKlineData(job, "1h", bigMS, base))
	}
	stgy.OnData(job, setAIKlineData(job, job.TimeFrame, startMS+359*15*60*1000, 100+359*0.05))
	return job
}

func setAIKlineData(job *strat.StratJob, tf string, timeMS int64, close float64) *strat.DataEvent {
	fields := engine.Of(job).Eng().SetData(&orm.DataSeries{
		Source: orm.SeriesSourceKline, Sid: job.Ins.ID, TimeFrame: tf,
		TimeMS: timeMS, EndMS: timeMS + 1, Closed: true,
		Values: map[string]any{
			"open": close - 0.2, "high": close + 0.8, "low": close - 0.7,
			"close": close, "volume": 1000.0,
		},
	})
	role := strat.DataRoleInfo
	if tf == job.TimeFrame {
		role = strat.DataRoleMain
	}
	return &strat.DataEvent{DataFields: fields, Role: role, Symbol: job.Ins}
}

func TestAITradeUsesConfiguredGRPCForOpenAndCloseSignals(t *testing.T) {
	server := &aiInferTestServer{predictions: [][]float64{{1}, {2}}}
	stgy := AITrade(&config.RunPolicyConfig{More: map[string]interface{}{
		aiGRPCAddrKey:      startAIInferTestServer(t, server),
		aiGRPCTimeoutMSKey: float64(300),
	}})
	stgy.Name = "rpc_ai:trade1"
	t.Cleanup(func() { stgy.OnShutDown(nil) })

	job := newAITradeTestJob(t, stgy)
	stgy.OnBatchJobs([]*strat.StratJob{job})
	snap := engine.Of(job).ExecutionSnapshot()
	if job.Orders().PendingEntries() != 1 || snap.Entrys[0].Tag != "long" || snap.Entrys[0].Short {
		t.Fatalf("long prediction did not open a long order: %+v", snap.Entrys)
	}

	requests, hadDeadline := server.snapshot()
	if !hadDeadline || len(requests) != 1 {
		t.Fatalf("expected one deadline-bound RPC, got calls=%d deadline=%v", len(requests), hadDeadline)
	}
	if got, want := requests[0].Mats["feas"].Shape, []int32{1, 50, 30}; !reflect.DeepEqual(got, want) {
		t.Fatalf("feature shape = %v, want %v", got, want)
	}
	if got, want := requests[0].Mats["feas2"].Shape, []int32{1, 50, 30}; !reflect.DeepEqual(got, want) {
		t.Fatalf("info feature shape = %v, want %v", got, want)
	}
	if got, want := requests[0].Mats["info"].Shape, []int32{1, 9}; !reflect.DeepEqual(got, want) {
		t.Fatalf("info shape = %v, want %v", got, want)
	}

	engine.Of(job).Eng().SetProjectedOrders([]*ormo.InOutOrder{{IOrder: &ormo.IOrder{Short: false}}}, nil)
	stgy.OnBatchJobs([]*strat.StratJob{job})
	snap = engine.Of(job).ExecutionSnapshot()
	if job.Orders().PendingExits() != 1 || snap.Exits[0].Tag != "exit_long" || snap.Exits[0].Dirt != core.OdDirtLong {
		t.Fatalf("short prediction did not close the long order: %+v", snap.Exits)
	}
	if job.Orders().PendingEntries() != 2 || !snap.Entrys[1].Short || snap.Entrys[1].Tag != "short" {
		t.Fatalf("short prediction did not open a short order: %+v", snap.Entrys)
	}
}

func TestAITradeSkipsUnreadyFeaturesAndTimesOutInference(t *testing.T) {
	server := &aiInferTestServer{delay: true}
	stgy := AITrade(&config.RunPolicyConfig{More: map[string]interface{}{
		aiGRPCAddrKey:      startAIInferTestServer(t, server),
		aiGRPCTimeoutMSKey: 20,
	}})
	stgy.Name = "rpc_ai:trade1"
	t.Cleanup(func() { stgy.OnShutDown(nil) })

	job := newAITradeTestJob(t, stgy)
	job.More.(*AIMore).feasBig = nil
	stgy.OnBatchJobs([]*strat.StratJob{job})
	if requests, _ := server.snapshot(); len(requests) != 0 {
		t.Fatalf("unready feature job unexpectedly called RPC %d times", len(requests))
	}

	stgy.OnData(job, &strat.DataEvent{
		DataFields: job.DataHub.Get("1h", orm.SeriesSourceKline, job.Ins.ID),
		Role:       strat.DataRoleInfo,
		Symbol:     job.Ins,
	})
	start := time.Now()
	stgy.OnBatchJobs([]*strat.StratJob{job})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("inference ignored configured timeout: %v", elapsed)
	}
	if job.Orders().PendingEntries() != 0 || job.Orders().PendingExits() != 0 {
		snap := engine.Of(job).ExecutionSnapshot()
		t.Fatalf("timed out inference mutated orders: entries=%+v exits=%+v", snap.Entrys, snap.Exits)
	}
	requests, hadDeadline := server.snapshot()
	if len(requests) != 1 || !hadDeadline {
		t.Fatalf("expected one deadline-bound timed RPC, got calls=%d deadline=%v", len(requests), hadDeadline)
	}
}

func TestAITradeUsesOnDataOnly(t *testing.T) {
	stgy := AITrade(&config.RunPolicyConfig{})
	if stgy.OnData == nil || stgy.OnBar != nil || stgy.OnBatchJobs == nil {
		t.Fatalf("callbacks not fully migrated: OnData=%v OnBar=%v OnBatchJobs=%v",
			stgy.OnData != nil, stgy.OnBar != nil, stgy.OnBatchJobs != nil)
	}
}
