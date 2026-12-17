package tmp

import (
	"github.com/banbox/banbot/config"
	"github.com/banbox/banbot/orm/ormo"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

// LimitOrder 限价单策略：当没有订单时，按价格的90%创建限价单，3个bar未成交则取消
func LimitOrder(pol *config.RunPolicyConfig) *strat.TradeStrat {
	return &strat.TradeStrat{
		Spec: strat.Spec{
			WarmupNum: 0,
		},
		Handlers: strat.Handlers{
			OnBar: func(s *strat.StratJob) {
				e := s.Env

				// 检查是否有活跃订单，如果有直接返回
				if s.Orders().Count(strat.Long) > 0 || s.Orders().Count(strat.Short) > 0 || s.IsWarmUp() {
					return
				}

				// 没有活跃订单时，创建限价单
				// 获取当前价格的90%作为限价买入价格
				currentPrice := e.Close.Get(0)
				limitPrice := currentPrice * 0.9997

				log.Info("trigger at", zap.Float64("price", limitPrice))
				// 创建限价买入订单，使用StopBars设置3个bar后自动取消
				s.Enter(strat.Long, strat.Tag("test"), strat.Limit(limitPrice), strat.StopBars(3), strat.Quiet())
			},
			OnOrderChange: func(s *strat.StratJob, od *ormo.InOutOrder, chgType int) {
				log.Info("order change", zap.Int64("order_id", od.ID), zap.Int("chg_type", chgType))
			},
		},
	}
}
