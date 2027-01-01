package checks

import (
	"context"

	"github.com/orbelhq/conformance/program"
)

// toolStarts checks the routes that an AI cannot use: they stop the start.
func toolStarts() []Check {
	return []Check{
		{Says: "refuses to start with two tools of the same name",
			Rules: []string{"U1"}, Step: 15, Run: refusesFaultyTool("same-name", listOrders)},
		{Says: "refuses to start when a tool has no sentence for the AI",
			Rules: []string{"U2"}, Step: 15, Run: refusesFaultyTool("empty-sentence", orders)},
		{Says: "refuses to start when a tool opens a session",
			Rules: []string{"U2"}, Step: 15, Run: refusesFaultyTool("sign-in", sessions)},
		{Says: "refuses to start when a tool asks for a recent sign in",
			Rules: []string{"U2", "J30"}, Step: 15, Run: refusesFaultyTool("recent-login", profile+"/close")},
		{Says: "refuses to start when a tool receives a file",
			Rules: []string{"U2"}, Step: 15, Run: refusesFaultyTool("received-file", pictures)},
		{Says: "refuses to start when a tool sends a file",
			Rules: []string{"U2"}, Step: 15, Run: refusesFaultyTool("sent-file", documents+"/{documentId}/file")},
		{Says: "refuses to start when a tool that asks for the version has another field of this name",
			Rules: []string{"U5"}, Step: 15, Run: refusesFaultyTool("version-field", orders+"/{orderId}")},
		{Says: "refuses to start with a tool and without the package, and gives the command to run",
			Rules: []string{"U2", "K10"}, Step: 15,
			Run: refusesFaultyWitness("tool-without-package", startRefusal{says: []string{"orbel add mcp"}})},
	}
}

// refusesFaultyTool starts a project of the folder `mcp/faults`. Its settings are right.
func refusesFaultyTool(name string, says ...string) func(context.Context, Witness) error {
	return onMCPWitness(refusesFaultyWitness(name, startRefusal{apiKeySettings(), says}))
}

// startPublicTools starts the project whose only tool is for everybody.
func startPublicTools(run func(context.Context, toolServer) error) func(context.Context, Witness) error {
	return onMCPWitness(onWitnessIn("public-tools", onSQLiteProject(
		withAPIKeyServer(program.Settings{}, func(ctx context.Context, server apiKeyServer) error {
			return run(ctx, toolServer{server})
		}),
	)))
}
