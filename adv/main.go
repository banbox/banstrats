package adv

import (
	"cmp"

	"github.com/banbox/banbot/cli"
	"github.com/banbox/banbot/cli/cmdkit"
	"github.com/spf13/cobra"
)

// Register 把`chart`命令组（kline、demo）注册到app上。
// 引擎已移除进程级命令注册表，导入本包不再自动注册；入口需在app.RunCmd()之前调用：
//
//	app := cli.NewApp()
//	adv.Register(app)
//	app.RunCmd()
func Register(app *cli.App) {
	app.AddGroup("chart", "generate chart commands")
	app.AddCommandFactory("chart", newKlineChartCommand)
	app.AddCommandFactory("chart", newDemoChartCommand)
}

const defaultSymbol = "BTC/USDT"

func newKlineChartCommand() *cobra.Command {
	var common cmdkit.Common
	var market, symbol, tf, timeRange string
	const defaultTF, defaultRange = "1d", "20241001-20250101"
	command := &cobra.Command{
		Use:   "kline",
		Short: "generate a kline chart with indicators",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			common.Capture(command.Flags())
			return genKlineChart(&common, market, cmp.Or(symbol, defaultSymbol), cmp.Or(tf, defaultTF), cmp.Or(timeRange, defaultRange))
		},
	}
	flags := command.Flags()
	flags.StringVar(&symbol, "pairs", defaultSymbol, "symbol to chart")
	flags.StringVar(&tf, "timeframes", defaultTF, "chart timeframe")
	flags.StringVar(&timeRange, "timerange", defaultRange, "chart time range (start-end)")
	flags.StringVar(&market, "market", "", "market label to read klines from; required when the configuration has several markets")
	common.Bind(flags)
	return command
}

func newDemoChartCommand() *cobra.Command {
	var common cmdkit.Common
	var market, symbol, tf, timeRange string
	command := &cobra.Command{
		Use:   "demo",
		Short: "generate a demo line chart",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			common.Capture(command.Flags())
			return genAnyChart(&common, market, symbol, tf, timeRange)
		},
	}
	flags := command.Flags()
	flags.StringVar(&market, "market", "", "market label to read klines from; required when the configuration has several markets")
	flags.StringVar(&symbol, "symbol", defaultSymbol, "symbol to chart")
	flags.StringVar(&tf, "timeframe", "1h", "chart timeframe")
	flags.StringVar(&timeRange, "timerange", "20241201-20250101", "chart time range (start-end)")
	common.Bind(flags)
	return command
}
