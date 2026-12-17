package rpc_ai

import (
	"github.com/banbox/banbot/data/feaserver"
	"github.com/banbox/banbot/strat"
)

func init() {
	strat.AddStratGroup("rpc_ai", map[string]strat.FuncMakeStrat{
		"trade1": AITrade,
	})
}

// RegisterFeaGenerators 把本包的特征生成器（任务"aifea"）注册到宿主创建的gRPC特征服务上。
// 引擎不再有全局的特征生成器注册表，`banbot tool data_server`也不会加载策略包的生成器：
// 需要在自己的进程里创建feaserver.DataServer，调用本函数并提供run（见HistRunner）。
func RegisterFeaGenerators(server *feaserver.DataServer, run HistRunner) {
	server.RegisterFeaGenerator("aifea", NewAiFeaGenerator(run))
}
