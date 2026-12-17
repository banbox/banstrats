package tmp

import (
	"time"

	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banbot/strat/engine"
	"github.com/banbox/banexg/log"
	ta "github.com/banbox/banta"
	"go.uber.org/zap"
)

// ChangePair 动态切换交易对
func ChangePair(pol *config.RunPolicyConfig) *strat.TradeStrat {
	changed := false
	return &strat.TradeStrat{
		Spec: strat.Spec{
			WarmupNum: 20,
		},
		Handlers: strat.Handlers{
			OnBar: func(s *strat.StratJob) {
				e := s.Env

				ma5 := ta.SMA(e.Close, 5)
				ma20 := ta.SMA(e.Close, 20)
				maCrx := ma5.Cross(ma20)

				if maCrx == 1 {
					s.Enter(strat.Long, strat.Tag("long"), strat.Quiet())
					if s.Orders().Count(strat.Short) > 0 {
						s.Exit(strat.Tag("exitS"), strat.OnSide(strat.Short), strat.Quiet())
					}
				} else if maCrx == -1 {
					s.Enter(strat.Short, strat.Tag("short"), strat.Quiet())
					if s.Orders().Count(strat.Long) > 0 {
						s.Exit(strat.Tag("exitL"), strat.OnSide(strat.Long), strat.Quiet())
					}
				}

				if e.BarNum > 1000 && !changed {
					changed = true
					log.Info("pair changed", zap.String("date", time.UnixMilli(e.TimeStop).UTC().Format("2006-01-02 15:04:05")))
					state, _ := engine.Of(s).Eng().Host().(*engine.State)
					_, err := engine.UpdatePairs(s.Strat, engine.PairUpdateReq{
						StrategyState: state,
						Add:           []string{"BTC", "BCH"},
						Remove:        []string{s.Ins.Symbol},
					})
					if err != nil {
						log.Error("update pairs fail", zap.Error(err))
					}
				}

			},
		},
	}
}
