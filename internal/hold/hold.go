// Package hold makes sure that nothing of an agent stays behind, also when Ground Control crashes, where the sandbox doesn't do that.
//
// Claude Code goes on when the program that started it is gone, and it starts each command apart from itself. So on Linux without the sandbox and on
// macOS there is a small program in between, which is this one: it waits for the end of Ground Control, and then ends all that the agent started. On
// Windows the system can do that, with a job.
//
//	func main() { hold.Hook(); … }
//
//	cmd := exec.Command(argv[0], argv[1:]...)   // argv is from hold.Around
//	held, err := hold.Prepare(cmd)
//	err = cmd.Start()
//	err = held.Started(cmd)
//	held.End()                                  // ends all of it. cmd.Wait returns then
package hold

const word = "hold-agent"
