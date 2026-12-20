// Command agentphone drives AgentPhone signups on browser-use cloud browsers.
package main

import (
	"os"

	"github.com/damironn/agentphone/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args))
}
