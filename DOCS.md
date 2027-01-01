# Overview

bluecollar is an embeddable agent harness written in Go. It is the loop that takes a request, decides what to do, asks a host to run tools, and answers. It is built for unattended work: someone sends a request and goes back to their day, so the answer has to be right without anyone checking, and a failure has to be reported as one.

## What it does

- It proves completion from a ledger. Every model call, tool call, decision and rejection is appended to a task's event ledger as it happens. A reply that claims the work is finished passes a deterministic completion gate that reads that ledger, and then a check, by a decision model, that the agent's own calls carried out every change the request asked for.
- It sizes the work before doing it. Intake decides what an inbound message means and how hard it is. The difficulty tier sets the model, the number of steps, the number of tool calls and the clock.
- It reports failure to the person who asked. A failed call opens failure debt that the loop has to repair or report. The report is written by the model, in the requester's language, from the recorded attempts.
- It owns no tools, identity or storage. A host hands it a tool set and a task store and calls `RunTurn`. Every tool call executes back in the host, as whoever asked for the work.

## What it is not

It is heavier than an interactive coding agent. For sitting beside a developer while they watch, a coding agent is the better tool. It is also pre-alpha: the exported API, the contract types and the event names change without notice, there is no release and no versioning policy, and anyone importing it should pin a commit.

## Where to go next

- [Quickstart](#quickstart) runs the command-line runner and embeds the loop in a few lines.
- [Architecture](#architecture) draws the line between the host and the harness.
- [Concepts](#concepts) follows a request from intake to the last word.
- [Contract](#contract) lists the types a host implements or fills in.

# Quickstart

### Build

```bash
go build ./...
go test ./...
```

The module needs Go 1.26 and depends on `github.com/google/jsonschema-go` and `github.com/ergochat/readline`. The ACP agent in `acpagent` is a package of this module, and `cmd/bluecollar-acp` is a second module that wraps it as a binary.

### Serve a model locally

```bash
OLLAMA_CONTEXT_LENGTH=32768 ollama serve &
ollama pull qwen3.5:4b
```

Ollama loads a model with a 4096-token window unless told otherwise. The loop's instructions and a reasoning model's thinking do not fit in that, and the turn fails with finish reason `length`.

### Run the command-line runner

```bash
go run ./cmd/bluecollar --model qwen3.5:4b "In one sentence, what is a POSIX user?"
```

`cmd/bluecollar` talks to any OpenAI-compatible endpoint (`--endpoint`, default `http://127.0.0.1:11434/v1`) and prints the ledger to stderr as the turn runs. It registers `bash`, `file_read`, `write`, `edit`, `image_read` and `plan` scoped to `--workspace`, plus `equip` when a decision model is configured. With a prompt it runs one turn and exits; with no arguments and a terminal it becomes a conversation.

| flag | effect |
| --- | --- |
| `--model` | the model to ask, or `BLUECOLLAR_MODEL` |
| `--endpoint`, `--api-key` | the chat completions endpoint and its bearer token |
| `--workspace` | the directory shell commands and file tools work in |
| `--exec-prefix` | a wrapper for every shell command, such as `docker exec -i <container>` |
| `--without-tools` | no tools at all, to watch the loop reason |
| `--without-intake` | skip intake and start a `low` task directly |
| `--timeout` | how long one turn may run, default five minutes |
| `--trace` | write the run as one file, JSON when the path ends in `.json` and Markdown otherwise |
| `--metrics` | write what the turn cost as `bench.RunMetrics` JSON |
| `--record-tape`, `--replay-tape` | record every model request and answer, or answer from a recording with no endpoint |

Intake needs a decision model, read from `BLUECOLLAR_DECISION_ENDPOINT`, `BLUECOLLAR_DECISION_API_KEY` and `BLUECOLLAR_DECISION_MODEL`. Without one the runner says so on stderr and starts the task anyway. A trace keeps everything the task carried, so read it before sending it anywhere. A tape is for replaying a run that went wrong; it is never evidence that the agent works.

### Embed the loop

`examples/clock` gives the model one tool and asks it the time in Paris.

```bash
go run ./examples/clock
# The current time in Paris is Thursday, September 24, 2026 at 2:42 AM.
```

```go
type clockInput struct {
	TimeZone string `json:"timeZone"`
}

type clockOutput struct {
	Time string `json:"time"`
}

func main() {
	ctx := context.Background()

	kernel := loop.NewAgentKernel(taskstate.NewTaskRunService(taskstate.NewTaskEventService()), taskstate.NewTaskStepService())
	kernel.UseLanguageModelProvider(openaicompatible.NewProvider("http://127.0.0.1:11434/v1", "", "qwen3.5:4b"))

	tools := toolcontract.NewToolSet(nil)
	toolcontract.RegisterToolFunction(tools, toolcontract.ToolFunction[clockInput, clockOutput]{
		Definition: toolcontract.ToolDefinition{
			Name:            "time_get",
			Description:     "Get the current date and time in one time zone.",
			Visibility:      toolcontract.ToolVisibilityModel,
			SideEffectClass: toolcontract.ToolSideEffectRead,
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["timeZone"],
				"properties":{"timeZone":{"type":"string","description":"an IANA time zone, such as Europe/Paris"}}}`),
			ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["time"],
				"properties":{"time":{"type":"string"}}}`)},
		},
		Handler: func(_ context.Context, input clockInput) (clockOutput, error) {
			location, errorValue := time.LoadLocation(input.TimeZone)
			if errorValue != nil {
				return clockOutput{}, errorValue
			}
			return clockOutput{Time: time.Now().In(location).Format("Monday 2 January 2006, 15:04")}, nil
		},
	})

	startTask := turnclassification.TurnDecision{
		Route:            agentcontract.TurnRouteStartTask,
		Classification:   agentcontract.IntakeClassificationBoundedTask,
		TaskShape:        agentcontract.TaskShapeMaintenanceTask,
		TaskLevel:        agentcontract.TaskLevelLow,
		InitialToolNames: []string{"time_get"},
	}
	result, errorValue := kernel.RunPlannedTurn(ctx, agentcontract.AgentTurnRequest{
		RequesterPersonID: "person-1",
		RequesterName:     "Alex",
		ConversationID:    "conversation-1",
		Prompt:            "What time is it in Paris right now?",
		ToolSet:           tools,
	}, turnclassification.Routing{Decision: &startTask})
	if errorValue != nil {
		log.Fatal(errorValue)
	}
	fmt.Println(result.FinishMessage)
}
```

- A tool reaches the model only when its descriptor is `visible` and carries a `ResultContract`, and the result is a JSON object.
- `RunTurn` refuses a turn that arrives without a routing decision; `RunPlannedTurn` takes one as an argument. The example fills one in by hand, naming the tool the work needs; the next section has intake decide it.
- The `taskstate` services keep everything in memory until a host that needs durability gives each one a repository through `UseRepository`.

### Route, then run

```go
request := agentcontract.AgentTurnRequest{
	RequesterPersonID: "person-1",
	RequesterName:     "Alex",
	ConversationID:    "conversation-1",
	Prompt:            "What time is it in Paris right now?",
	ToolSet:           tools,
}
planner := intake.NewDecisionPlanner(decisions.ConfiguredDecisionModel(os.Stderr), nil)
router := intake.NewTurnRouter(openaicompatible.NewProvider("http://127.0.0.1:11434/v1", "", "qwen3.5:4b"), planner, agentcontract.IntakeOptions{IsEnabled: true})
decision, errorValue := router.Plan(ctx, agentcontract.AgentRequest{
	RequesterPersonID: request.RequesterPersonID,
	RequesterName:     request.RequesterName,
	ConversationID:    request.ConversationID,
	Prompt:            request.Prompt,
	ToolSet:           request.ToolSet,
})
if errorValue != nil {
	decision = turnclassification.TurnDecision{
		Route:            agentcontract.TurnRouteStartTask,
		Classification:   agentcontract.IntakeClassificationBoundedTask,
		TaskShape:        agentcontract.TaskShapeMaintenanceTask,
		TaskLevel:        agentcontract.TaskLevelLow,
		InitialToolNames: []string{"time_get"},
	}
}
result, errorValue := kernel.RunPlannedTurn(ctx, request, turnclassification.Routing{Decision: &decision})
```

`RunTurn` fails a turn that arrives without a routing decision: the host routes before it hands a turn to the harness, and `RunPlannedTurn` is the entry for a turn that is already planned. `result.TaskRun.Status` is where the task ended and `result.FinishMessage` is what the requester reads.

# Architecture

A host and a harness compile against one contract package. The host decides who a tool call runs as; the harness decides which call to make.

```
host  ──── agentcontract.Harness ────  bluecollar
  │                                        │
  │ owns: tools, identity, task store,     │ owns: the turn loop, skills,
  │       routing, approvals, isolation    │       completion judgment
  │                                        │
  └──────── executes every tool call ──────┘
```

### The port

```go
type Harness interface {
	RunTurn(context.Context, AgentTurnRequest) (AgentTurnResult, error)
}
```

The port used to be nine methods. Routing and one-shot replies came off it, and the host decides whether a message is for the agent at all: who it is addressed to, whether to answer, react or ignore it, and what to do with a task already running. What remains for the harness is planning the work a turn starts, which `intake` does from the facts the host hands over. A harness that implements only `RunTurn` is complete.

### Who owns what

| layer | owns |
| --- | --- |
| host | connectors and messengers, tool execution and its isolation boundary, the task store, approvals, the agent's identity, the workspace layout, company context |
| blueprotocol: `agentcontract`, `toolcontract`, `model`, `taskstate`, `holdrecord` | the vocabulary both sides speak: requests and results, tool descriptors and results, model ports, task runs and ledger events, approval holds |
| `loop` | the turn: action schema, plan, tool exposure, completion gate and change check, recovery, budgets, context building and compaction |
| `intake` | what a turn asks for: work, relation, clarification, task shape, likely tools and skills |

A harness that executes its own tools defeats the host's isolation boundary and is not a valid implementation of this contract. With no identity supplied the agent calls itself "the assistant" and knows nothing about where it runs.

A host can project each requester to a POSIX user and run every tool call as that user, so the permission boundary is the operating system's. `cmd/bluecollar` and `cmd/bluecollar-acp` are two more, small enough to read in one sitting.

### Packages

The contract packages come from the blueprotocol module, pinned as the `.dependency/blueprotocol` submodule.

| path | holds |
| --- | --- |
| `.dependency/blueprotocol/` | the contract packages `agentcontract`, `toolcontract`, `model`, `taskstate`, `holdrecord`, `acpupdate` and `evaltest`, shared with the host as the blueprotocol submodule |
| `turnclassification/` | the names and normalization of a turn's route, task shape, task level and deliverable, shared by `intake` and `loop` |
| `iterationcost/` | what one iteration costs, the patience a model call is given and the budget profile of each task level |
| `turnclock/` | the turn's clock, which stops while an approval waits on the requester |
| `llmcalls/` | the schema names of the model calls bluecollar makes |
| `toolexposure/` | the tool names the loop compares and treats specially |
| `messageimages/` | the image parts of a message |
| `contextdescription/` | the prompt text that describes the active goal and the prior task |
| `decisionconfig/` | the decision model, configured from `BLUECOLLAR_DECISION_ENDPOINT`, `BLUECOLLAR_DECISION_API_KEY` and `BLUECOLLAR_DECISION_MODEL` |
| `model/tape/` | recording and replaying model calls |
| `loop/` | the agent loop, `AgentKernel` and `AgentTurnRunner` |
| `intake/` | the turn router and the decision planner |
| `turnstream/` | a view of a turn's ledger events as they are appended |
| `trace/` | one run's ledger rendered as a single JSON or Markdown file |
| `bench/` | run metrics and a runner that measures any `Harness` |
| `cmd/bluecollar/` | the command-line runner |
| `acpagent/` | the loop as an importable Agent Client Protocol agent |
| `cmd/bluecollar-acp/` | the binary around `acpagent`, in its own module |

### ACP

`acpagent` runs the loop as an [Agent Client Protocol](https://agentclientprotocol.com) agent. It owns no tools: the tool catalog arrives on the MCP servers the host names when it opens a session, and a tool's `toolcontract/descriptor` metadata becomes its descriptor whole, hidden tools such as `ask_input` included (the approval facts also travel alone as `toolcontract/requiresApproval`, `toolcontract/hostGated` (the host gates this call, so the agent does not ask again), `toolcontract/sideEffectClass`, `toolcontract/approvalInputFields` and `toolcontract/approvalQuotedFields` for hosts that publish only those; the names live in `toolcontract/mcp_meta.go`), and a call's result arrives whole, effects and failure among it, from `toolcontract/result`, and an image a tool returns reaches the model as an image that reloads by its `toolcontract/attachmentDevicePath` after a replay. Ledger events go out on `session/update`, tool calls as the standard variants and every event's name, body and exact text in `_meta`. A host that kept those records hands them back in the prompt's `_meta`, and the turn resumes on the work they describe. The prompt's response carries the loop's whole turn result, the reply and the verdict among it, in `_meta` under `bluecollar.dev/turn-result`, because the reply is not a message the client renders. A host hands over the facts of the turn it built, the active goal, the prior task, a scheduled run and the context it shows people among them, under `bluecollar.dev/turn-request` in the prompt's `_meta`. The agent plans the turn from them: a run the host resumes (`IsRuntimeRestartResume`) and a reply to the question the run asked (`PendingInput`) continue without a planning call, a `TaskLevel` the host pins replaces the planner's, and everything else goes through the turn router. A turn handed a `PrecomputedTurnDecision` is not planned again. A host steers a running turn with the `_bluecollar.dev/steer` extension notification, and names the run it wants with the `bluecollar.dev/task-run` key in the prompt's `_meta`. The host's standing instructions go in the same `_meta` under `bluecollar.dev/instruction-bundle`. The skills it offers are resources on the same MCP servers, one each at `skill:///<name>`: listing them, in pages, carries what each is for under `blueprotocol/skill`, and a skill's text is fetched only once the turn chose it. The skills a host pins ride in the turn request's `PinnedSkillNames`. An agent handed neither instructions nor skills reads `.agents/skills` under the session's working directory.

# Concepts

These pages follow one request through the loop. The names match the code, so each page can be read beside the package it describes.

## Intake

Plans a turn from the facts the host hands over before it runs.

`intake.DecisionPlanner` asks every closed question about a message in one call to a decision model. Each question is a `choice` among named options or a `noul`, a probability that a statement is true. The chat model is asked only for words. Whether a message is addressed to the agent, deserves a reaction, or belongs to a task that is already running belongs to the host and is not asked here.

The first question is `work`: none, easy, normal, hard, impossible or unclear. `agentcontract.WorkQuestion` and `agentcontract.ReadWork` define it once, so a host gateway asks it in the same words and reads it by the same rule. A host that has already judged it hands the answer over as `DecidedWork`, and the planner does not ask it again. It is read in two weighings, because a single option facing several would otherwise lose to a belief split between them: there is work when everything but none outweighs none, and it is impossible or unclear when that option outweighs easy, normal and hard together. Unclear means nothing can start until the sender answers one question; a firing, which has nobody to ask, never reads it. Otherwise the likeliest of the three is the level, easy, normal and hard being `low`, `medium` and `high`. Two facts make the work a given and leave only its level to read: a scheduled firing, and a message that continues or revises the active goal.

The state names the tools the agent can call (`callableTools`), so work any of them does reads as work. The rest is asked only about doable work: how the work stands to an active goal when there is one (`relation`), the expected number of tools, the task shape, the deliverable kind, requested output formats and, when a prior task is in the facts, how the message relates to it. The language the message is written in is asked only when the host names none. When the host decided that there is no doable work and names the language, the planner asks nothing.

`intake.TurnRouter` turns those answers into a `TurnDecision` whose route follows from them:

| answers | route |
| --- | --- |
| no work | `answer_question` |
| impossible | `give_up` |
| unclear | `clarify` |
| doable, input to the active goal | `continue_task` |
| doable, redirecting the active goal | `revise_task` |
| doable otherwise | `start_task` |

No route ends a turn without work or words. Whether a message deserves only a reaction is the host's call, made before a turn starts. `answer_meta` is still a route name that a recorded decision may carry, and planning never produces it.

A request for slides or another visual deliverable is raised to `xhigh`. When the route starts, continues or revises work, one chat call writes the expected results: what should exist when the work is done and which tool result, file or link proves it. The other routes that need words (`clarify`, `answer_question`, `answer_meta`, `give_up`) get them from the same kind of call.

## Plan

Records the goal, its steps and the task's level.

`plan` is a kernel tool whose input is a goal, a list of steps with statuses, and a `level`. A level above the current one widens the budget to that level's profile; a plan never narrows it. Tasks at `medium` and above are expected to plan, and a state-changing call made before any plan exists gets one nudge to record one.

A plan narrows no tools. From one ordinary iteration to the next the request only grows at its end, so the part before it is served from cache, which `TestNativeActionRequestFollowsStandardAppendOnlyCacheablePrefix` asserts.

## Tools and the kernel

The fixed tool names every host is expected to provide, plus whatever else the host registers.

The model's kernel is `read`, `write`, `edit`, `bash`, `plan` and `equip`. The first four are the work. `plan` sizes and steps the task. `equip` takes a sentence describing a need and answers with the tools that serve it and the skills that guide it, through `agentcontract.ToolSelector`, which `intake.DecisionPlanner` implements. The tools are callable on the next step and the skills' text is read into the conversation.

The names are constants in blueprotocol's `toolcontract/kernel_tools.go`. The descriptors behind them belong to the host, which marks a tool as kernel by setting its `ProviderID` to `kernel`. Kernel tools stay callable, and stay valid as required evidence, even when the host marks their availability denied; a command the actor may not run fails at execution. `toolcontract` also names tools the runtime calls on the model's behalf: `ask_input` and `file_deliver` run behind a reply, and `file_read`, `file_preview`, `file_delete`, `image_read`, `skill_search` and `conversation_history` are available to hosts that register them. Records written under the retired names `shell`, `file_write`, `file_edit` and `find_tools` are read as `bash`, `write`, `edit` and `equip`.

Beyond the kernel, a turn may call any tool the host registered for it and has available; the host narrows that with `ToolSet.WithRegisteredToolNamesLimitedTo`. Which of them are written out in the prompt is a separate matter. The tools a turn starts with, the ones it has called, recovery tools and a file the contract asks for are always written out. Chosen tools follow, likeliest first, and then the tools the chosen skills name, up to `toolResultContextLimit` bytes of text. Past that a tool is listed by name, and a call whose input does not fit is answered with its schema.

Intake and `equip` choose from tools and skills the same way (`intake/catalog_choice.go`). The decision model is asked about every entry while that takes at most four requests. In a larger catalog each source, a plugin or a tool server, is one shelf: its entries by name and the start of their descriptions, up to 4,000 bytes. The model first says which shelves hold something the work needs, and only the entries on those are asked about with their whole description. A source too large for a shelf is never cut into pieces, because a piece of it means nothing to pass over: every entry in it is asked about. A request that fails loses what it asked about and nothing else, and `equip` tells the model how many entries that was. Each choice leaves a `catalogChoice` on the ledger with what was asked, what failed and every probability above 0.05.

## Actions

The four ways a model can end a step.

| action | effect |
| --- | --- |
| `continue` | call one tool with its input |
| `reply` | speak; `final` makes it the last word, `expectsAnswer` pauses on a question, `choices` offers buttons, `card` offers a form the messenger draws, `attachments` delivers files |
| `fail` | report a blocker; `message` is the reply the requester reads |
| `delegate` | hand a self-contained piece to a child turn, only when `TurnOptions.DelegationLimit` is set |

Actions are native tool calls, one function per action, with parallel calls enabled and `tool_choice` left unset on the first sample of each step. Assistant text that ends with `finish_reason: stop` is a proposed final reply and goes through the same gate. Text has no `attachments`, so it cannot carry a file, and the `reply` description and the system instruction tell the model so. Once a refusal finds a finished file undelivered, every step asks for a call (`tool_choice: required`) until a file is delivered. A malformed action comes back as a typed validation issue naming the field, and the step is asked again, at most twice. `finish`, `ask_input`, `file_deliver`, `request_tools` and `plan_update` are retired from the model's vocabulary, and `loop/model_facing_vocabulary_test.go` fails if any of them reaches a prompt.

A reply with attachments invokes `file_deliver` and a reply with `expectsAnswer` invokes `ask_input`, so both leave a tool observation the completion gate can read. A question pauses the task in `waiting_user_input` through the host's `ask_input`, and the answer rebuilds the turn from the ledger and its checkpoint, so a restart in between loses no work. When an approval, a question or a restart stopped the turn partway through a response's calls, the resumed model is told which of them never ran.

A delegated child runs with the same identity and tool set, its own outcome contract and completion gate, and no delegation of its own. The host still executes every call, so a child reaches nothing its parent could not.

## Outcome contract

What intake and the selected skills expect the task to involve.

An `OutcomeContract` carries attachment suffixes, expected results and an artifact requirement. It is built from intake's expected results and the requested output formats, and it names no tool: the model picks its tools from what the selected skills, the pins and `equip` put in reach, and a contract that asks for a file keeps `file_deliver` in reach. It is a guess about the work, so it never decides whether the work is done.

A follow-up turn does not inherit the previous task's contract. The host supplies the previous task's prompt, recorded calls, failures, effects and contract as context, the current intake reads the latest message against them, and the goal keeps the original instruction beside the latest message.

## Completion gate

What a final reply has to pass before the task completes.

The deterministic part checks facts only. A final reply must claim `goalSatisfied` and report no remaining work, and delivered attachments must exist and validate. When the last `file_deliver` call failed, the reply is sent back until a later one succeeds, and a stop at a limit does not count that state as done. A URL a tool published during the turn belongs in the reply. When the reply gives none of them, the rewrite below adds it and no work is sent back. A failed delivery is the model's own statement that the person should receive a file, so another successful call does not settle it. The reply carries every file this turn handed to delivery that an earlier reply has not already sent. A final reply whose words an earlier reply already delivered, and which carries no file, completes the task without being sent again (`ReplySuppressionReason` names the earlier reply).

When the turn starts, and while the work runs, one model call lists the changes the request asks for, each a short sentence in the request's language, such as `분기 결산 업무를 7월 24일 마감으로 추가`. The latest message about the request wins, so an answer to a question the run asked is read with the request it answers. A request that asks only for words expects no change and skips the check, and so does a run with no tool that can change something: one that declares an effect or a side effect class past read and computation. A shell counts, so a run whose only tool is `bash` is still judged. The list is recorded as `completion.expected_changes`.

After the facts, the decision model judges every expected change against `sideEffects`: every call the agent made that can change something, in order, with its input, whether it succeeded, its result or error, and the records it recorded changing. A call that did not succeed changed nothing. An identical call made twice shows once, and of the calls that record no change of their own, such as shell commands, the last six are kept. A change already in place records nothing, so the last four lookups go beside the side effects, and the question counts a change as already so only when the lookups or the side effects show it. Each sentence was written before the work started, so the question reads it against the request's own words and requires nothing the request does not state. A delivered file can also carry `holds` on its `toolcontract.FileAttachment`: what its writer recorded the file holds, such as its tables, views, charts, given values and blanks. The host reads it as the person and builds it with `toolcontract.FileHoldsOf`, which refuses anything over `FileHoldsMaximumBytes` whole. When any file carries holds, every record of its type shows only as a delivered file: a neutral reference such as `file 1`, its type, its size and its latest holds. Its name, its path, the input of the calls that made it and the calls that record no change are left out. In the live evaluation a filename that still named the asked recipient outweighed holds naming another. The question then asks that each part and value the request states be in the holds, and says that a blank for a value nobody gave, an unmentioned part and the layout are never failures. It answers per change whether it was carried out; below 0.6 it is unmet. When a change is unmet, a second call asks what it still lacks: `work_left`, which the work can still do, `file_delivery`, a finished file that was never attached, offered only while no file was delivered, or `requester_information`, a value or fact the request never gave that the records show the work could not support, such as blanks a file's holds mark withdrawn. The verdict is `completion.change_check`, with `awaitsRequester` and the probability of each in `requesterOnly`. When every unmet change awaits the requester, the turn ends `blocked` and the final reply names what is missing and offers to finish once it is given. Otherwise an unmet change sends the loop back with the change and why, and one awaiting the requester is named as such. If the second call fails, the change counts as work left and `gapCheckError` records why. When the check cannot run, the ledger records `completion.check_degraded` and the facts stand.

One verdict ends a turn, and it sends a final reply back at most twice over the same gap. A gap is what the refusal was about: the claim, the delivery, an invalid file or the unmet changes. Fewer unmet changes than before make a new gap, so work that advances keeps its chances and the count still runs out. On the third time the turn ends over the gap. When the gap is only what the reply claimed and the change check confirms every asked change, the task is `completed`. Otherwise it ends `blocked` with the reason `requested work was left undone`, and the reply, in `UserNotice`, says what was not done. `reply` and `fail` stay in the action schema and callable all through a turn, so the tools ahead of the conversation keep the same bytes.

A refusal records the SHA-256 digest of everything the check judged except the clock. When a later check would judge a state with the same digest, the decision model is not asked again. The ledger records the earlier verdict with `repeatsRefusalOf`, the run ends `blocked`, and the model settles the disagreement in the final reply. The verdict is a score and can be wrong, so the rewrite is not told that the changes are missing. It is told which ones the check did not find, with every side effect and the lookups the check read: it keeps what the reply says where they show the change done or already so, and says what was not done or what differs where they do not. It is told every side effect, so it never says a call that succeeded did not happen, and the files the reply carries, and that they were made and are attached, so it says an attached file is attached and asks the person to check it against the request.

A tool result can carry `replyNotes`: what the reply that carries it must tell the person, such as values a delivery left blank or defects it could not repair. A final reply that names its own attachments has them delivered with it, after the model wrote it, so when that delivery returns notes the reply is rewritten once (`bluecollar_delivery_notes_reply`) to state them and to stop describing what the delivery left blank. A delivery the model called before writing the reply needs no rewrite, because the model read its result. A stop at a limit does not count such a state as done.

While budget remains, only the model ends a task. The runtime does not attach a file or write a final reply on its behalf; an undelivered file is an unmet `file attached`, and the model delivers it.

## Recovery and fail

What happens after a tool call fails.

A failed call opens failure debt. While debt exists, a final reply has to say how the debt was resolved: `recovered_with_success`, or `no_tool_fallback` when the answer can be given without the failed tool.

Recovery spends from typed allowances:

| allowance | default |
| --- | --- |
| corrected retry | 1 |
| alternate route | 1 |
| adjacent tool | 2 |
| no-tool fallback | 1 |

These are ceilings. The model can report a blocker immediately when the available tools cannot repair it. Another attempt needs evidence that it addresses the recorded cause, and a failure signature that repeats three times closes that route. A result-validation failure can arrive after a mutation, so an uncertain write calls for inspecting current state before writing again.

The first `fail` of a turn comes back once when the runtime has recorded nothing that stops the task: no outstanding failure, no reply sent back, and budget to spare. A second `fail` ends the task.

`fail` carries a `message`, and that message is the reply, delivered through the terminal report path. The model reads the attempts the runtime recorded as `FailureReportFacts` and words the blocker from them; it never copies them back, and the runtime writes its own record of them into the failure report. Runtime recovery guidance is a system message; only executed calls become tool-call and result pairs, so one failed call never looks like two.

Progress is counted in novel results: a successful call whose output does not repeat an earlier one, a new failure fingerprint, a delivered attachment. After three consecutive actions without one, the loop steers the model toward a suggested tool, a recovery route or the exit, up to four times, then stops the run.

## Budgets

How many steps, tool calls and minutes a task may spend.

The level picks a profile. The first working tier is the 95th percentile of measured successful runs, and each tier above doubles:

| level | steps | tool calls | clock before measurement |
| --- | --- | --- | --- |
| `xlow` | 4 | 1 | 1.4 min |
| `low` | 20 | 13 | 7 min |
| `medium` | 40 | 26 | 14 min |
| `high` | 80 | 52 | 28 min |
| `xhigh` | 160 | 104 | 56 min |
| `max` | 320 | 208 | 112 min |

The clock is steps × cost of one step × 2. Before any call is measured, one step is assumed to cost 200 ms plus 205 output tokens at 20 tokens a second, the slowest speed the product plans for. After that, it is the median wall time of the model in use over its last hundred calls, bounded below by one second and above by two minutes a step. A host that sets an explicit wall keeps it.

The clock counts only time the task spends working. While an approval question waits on the requester it stops, so an answer given an hour later finds the turn with the time it had when it asked. A host cancellation still ends the wait at once.

When the step, tool call or time limit arrives, the loop extends once per task to the next level's profile, only when the budget came from the level, and records `agent.budget_extended_one_level`. The model stays the one chosen when the task started. At the next limit the task stops, and the stop asks the same question a final reply does. It completes when the change check confirms every change the request asked for, or when the model's last call said the goal was done and the check does not refuse it. Completion is recorded before the reply is written, so a reply that runs out of time falls back to a plain sentence and never loses finished work. Any other stop reports how far the task got.

A single model call that runs past twelve times the model's median is cancelled and reissued on the caller's deadline, and the ledger records the cut. Intake calls follow the same rule. A caller cancelling the turn is never retried.

## Context

What the model reads on each step, and what happens when it grows.

The system instruction is fixed at the start of the run. Each request carries the requester, the company, the visible conversation, memory facts, the active goal, the plan, a step budget and the observations so far, replayed as native tool calls and results.

A tool result larger than its share of the context has its middle elided. A host that registers a `ToolResultSpillStore` receives the full output and the model is told where to read it. The share comes from the declared context window.

Compaction starts when the estimated prompt passes 60 percent of the context window, or 96,000 tokens when no window is declared. For native tool calling, the estimate counts full call arguments, results and tool definitions in the request sent to the model. Requests within this budget make no compaction calls.

The execution model summarizes non-tool input and assistant output into strict task-state JSON: goal, context, constraints, completed and pending steps, artifacts, decisions, exhausted recovery routes, active failures, open questions, next plan and observation references. The configured decision model judges older tool records in one batch using that state, the original non-tool input and full call arguments and results. Only an explicit false answer permits omission. Missing, invalid or failed decisions retain records. Recorded effects, artifact delivery, active failure recovery and the ten recent observations stay protected; declared dependencies remain available.

Tool omission preserves assistant output and conversation messages. If the request still exceeds its budget, the same summary replaces older conversation and assistant output while relevant tool records remain. The current request and latest conversation message stay verbatim. A projection that does not reduce the estimated request is discarded. The ledger retains originals; a registered `ToolResultSpillStore` also saves replaced records and conversation with a retrieval hint. Without a decision model, existing result elision remains available and conversation can still be summarized; tool records are not removed by an unperformed relevance judgment.

## Model tiers

Which model answers a task.

`AgentKernel.UseTaskTierLanguageModels` takes one provider per level. The kernel picks the provider for the level intake decided, falling back to the provider set with `UseLanguageModelProvider`. Classification uses the `xlow` provider when there is one. Routing, tiering and usage accounting beyond that belong to the host.

## Decision model

The port every closed question goes through.

```go
type DecisionModel interface {
	Decide(context.Context, DecisionRequest) (DecisionResponse, error)
}
```

A request carries a state document and a map of named questions. Each answer carries the chosen option with its probabilities, or a `noul` value between 0 and 1. `model/decisions` in blueprotocol implements it against a decisions endpoint, which `decisionconfig` configures from `BLUECOLLAR_DECISION_ENDPOINT`, `BLUECOLLAR_DECISION_API_KEY` and `BLUECOLLAR_DECISION_MODEL`. A request may also carry `Images`, each a media type and its bytes. When it does, `model/decisions` sends `state` as a list of content parts, the state as one text part followed by one `image_url` data URL per image, because the endpoint ignores an image placed inside a JSON state. Tool selection splits a catalog too large for one request into byte-balanced batches that never ask about a tool twice.

## Ledger

The append-only record every other mechanism reads.

Each model call, tool call, decision, grant, rejection and failure is a `TaskEvent` with a name and its full body. Tool events follow `tool.<name>.requested` and `tool.<name>.result`; approvals use `approval.hold_opened` and `approval.hold_spent`. The completion gate and change check read the ledger, `bench` measures from it, `--trace` renders it, `turnstream` mirrors it, and a restart resumes from it. A task that waits days for an approval continues by re-driving a turn from what the ledger says.

# Contract

The types a host fills in or implements. They live in blueprotocol (`agentcontract`, `toolcontract`, `model` and `taskstate`), so a host can depend on them without depending on the loop or on bluecollar.

## AgentTurnRequest

Everything the harness refuses to assume about a turn.

| field | carries |
| --- | --- |
| `RequesterPersonID`, `RequesterName`, `RequesterCallingName`, `RequesterHandle`, `RequesterCircles` | who is asking |
| `AgentIdentity` | the name and handle the agent answers to |
| `Prompt`, `InputParts` | the message and its attachments |
| `ResponseLanguage` | the language of every reply, as a code or an English name from `toolcontract.ResponseLanguages`; empty lets intake read it from the message |
| `ConversationID`, `ConversationType`, `VisibleContext` | where it was said and what surrounds it |
| `MemoryFacts` | what the host recalled for this requester |
| `ToolSet`, `PinnedToolNames`, `LikelyToolNames`, `AvailableSkills` | what the agent may call and read |
| `WorkspaceRootPath`, `WorkspaceDefaultPath`, `ActivePaths` | where files live |
| `ActiveGoal`, `PriorTask`, `ScheduledRun`, `CarriedOutCalls` | work already in flight or on record |
| `TurnStartedAt`, `ExecutionStartedAt`, `EnvironmentNow` | the clocks |
| `CheckpointSender` | where progress updates go |

`ExecutionStartedAt` lets a host start the execution budget after its own routing phase while the caller's deadline still caps the run. `AgentTurnResult` returns the task run and its status, the finish message or user notice, attachments and recovery actions.

## Tool descriptor

What a tool is, as the harness sees it.

A `ToolDescriptor` has a name, a description, optional `WhenToUse` and `WhenNotToUse` sentences, input and output schemas, a result contract, a visibility, a side-effect class, and approval, idempotency and timeout fields. The model reads the description followed by the two sentences; the negative one should name the tool that is correct instead.

| visibility | meaning |
| --- | --- |
| `visible` | offered to the model; also requires a `ResultContract` |
| `hidden` | never offered; the runtime may call it |
| `control` | a control surface outside the model's choices |

Input schemas sent to a model stay provider-portable: string enums, no `const`, and no `$ref` without its `$defs`. `loop/action_schema_portability_test.go` walks every native tool's parameters to enforce it. A tool that arrives through a `ToolProvider` is validated before it is registered: a model-visible tool needs a result contract, a model-visible tool that changes something needs an `InputIntentSchema`, and a provider that fails is quarantined.

## Side-effect class

What running a tool changes, which decides approval and completion evidence.

| class | needs side-effect evidence |
| --- | --- |
| `none`, `read`, `computation` | no |
| `state_change`, `workspace_write`, `external_write`, `external_send`, `external_publish`, `platform_reply`, `local_file`, `connect`, `destructive`, `approval` | yes |

The loop reads the class from `SideEffectClass`, or from the recovery card's `SideEffect` when that is empty, and accepts `readonly`, `compute` and `write` style spellings. `RequiresApproval` lets a host pause a call for a person's decision, so the decision comes from what a tool does. An approval answers the one call it was asked about.

## Tool result

What a tool hands back.

A `ToolResult` carries content, optional JSON data, attachments, resource effects and, on failure, a `ToolFailure` with a kind, a code, a stage and a summary safe to show a user. The kinds are `dependency_unavailable`, `permission_denied`, `invalid_input`, `not_found`, `rate_limited`, `external_service`, `interaction_required`, `policy_blocked` and `unknown`. A `ResultContract` can declare the effects a result proves (`ObjectType`, `Effect`, the result field holding the identity), which is what lets the gate match a recorded effect to the contract.

## Memory facts

What a host recalled, rendered into the turn's context.

```go
type MemoryFact struct {
	FactID            string
	ScopeType         string
	NamespaceID       string
	Content           string
	Score             float64
	SourceEpisodeID   string
	SourceKind        string
	ValidAt           time.Time
}
```

`BuildMemoryContext` renders one statement to a line under "What you already know", dated where the fact carries a date, and cuts a statement at 240 characters. The score, the origin and the source kind say how a fact was found rather than what it says, so they are left out of a prompt that is charged on every turn. Filtering what a requester may see is the host's job before the facts arrive.

## Task state

The record of a task, and the services over it.

A `TaskRun` moves through nine statuses: `planned`, `running`, `waiting_user_input`, `waiting_approval`, `blocked`, `interrupted`, `completed`, `failed` and `cancelled`. `taskstate.TaskRunStore`, `TaskStepStore` and `TaskArtifactStore` are the interfaces the kernel needs. The shipped services keep everything in memory and write through to a repository set with `UseRepository`. A cancel can be registered against a running task so it arrives while the turn is running, and an interrupted run is resumed at most once.

## Model ports

How a language model reaches the harness.

```go
type LanguageModelProvider interface {
	GenerateResponse(context.Context, string) (string, error)
	GenerateStructuredResponse(context.Context, StructuredResponseRequest) (StructuredResponse, error)
}
```

`model/openaicompatible` implements it against any `/chat/completions` endpoint. It retries a transient failure up to three times with an exponential delay starting at one second and capped at 30 seconds, honoring `Retry-After`, and replays `reasoning_content` in the field it arrived in. `model/tape` records and replays a run. Hosts that need routing or accounting bring their own provider.

# Evaluation

An agent is a model and a harness together, so a benchmark score alone does not say which half earned it. `bench` holds the model, the task and the verifier fixed and swaps only the harness.

### Run metrics

`bench.RunMetrics` is derived from the event ledger a turn already writes, so a measured run is the run that ran. `bench.Runner` drives tasks through any `agentcontract.Harness` and asks the benchmark's own verifier; a task nobody checked stays `unverified`.

| what it reports | why |
| --- | --- |
| prompt tokens per turn | what a harness puts in front of the model is what a pass rate hides |
| cached prompt tokens | two harnesses can send the same bytes and pay very differently |
| turns, tool calls, failed tool calls | how much work it took |
| approval holds | held calls are counted apart from failures |
| recovery attempts | whether it recovered or thrashed |
| cost per passed task | a harness that burns money failing is not the cheap one |
| wall clock, model latency | how much of the wait was the model |

### Terminal-Bench

[`bench/terminalbench/README.md`](https://github.com/yeomyeonggeori/bluecollar/blob/main/bench/terminalbench/README.md) puts `cmd/bluecollar` on Terminal-Bench, reaching each task container through `docker exec`, and compares it with another open-source loop on the same model, tasks and verifier. It is a running log of every sweep. Its pass rates are not terminal-bench-core scores, because both harnesses run with raised timeouts.

The column the write-up keeps returning to is failure reporting: across 188 runs the grader failed, bluecollar told the requester it could not finish in 91; across 30 failed runs of the other loop, in none.

### Where the budgets come from

`bench/derive-budgets` reads the step and tool call distributions off runs that succeeded. The first working tier is their 95th percentile and each tier doubles, and `loop/task_level_profile_test.go` fails when the first tier drifts from that percentile. The measurement came from container coding tasks, and a thin sample of successes, so it is a starting point to re-derive from product runs.

### Prompt budget

`loop/testdata/prompt-budget.json` records what two fixture turns assemble, and `maximumTotalBytes` (16 KiB) is the ceiling. Any change that grows or shrinks what the model reads fails the test until the file is updated, so the difference lands in the diff a reviewer reads. Today the fixtures assemble 11.4 KB and 9.7 KB, and the largest item in each is the action schema, larger than the instruction and the tool catalog together. The test needs no credentials and calls no model.

### Guarantees as tests

The loop's guarantees are written as tests, so their names are the specification:

```bash
go test -run 'Checkpoint|Resume|Approval' -v ./loop
```

CI runs `gofmt`, `go vet`, `go build` and `go test`, then the same inside the ACP module, with no network, credentials or database. Live model evaluations sit behind the `llmeval` build tag and never run by default. Building with `-tags llmeval` is the request to run them, so an evaluation missing an input fails and names it; `evaltest` holds the checks, and a new evaluation calls it instead of `t.Skip`. Each one states its variables in the failure: `BLUECOLLAR_RECOVERY_LIVE=1` and the model variables for `loop`, and `BLUECOLLAR_SELECTION_BENCH_CATALOG` with `BLUECOLLAR_DECISION_API_KEY` and `BLUECOLLAR_DECISION_MODEL` for `intake`.

# Q&A

**Why does the host not route?** It decides whether a message reaches the agent, because that depends on the messenger, the running tasks and who is asking. Once it does, planning the work is the harness's: `acpagent` plans a turn from the facts it is handed, and `intake` is there for a host that runs the loop in process.

**Why a change check after a deterministic gate?** The gate can check that a required call succeeded. It cannot read whether the calls did what was asked. The check reads the agent's own calls against the request's words, and it never reads the reply, so a confident reply cannot pass it.

**Why is the budget a ceiling on steps and not on tokens?** A step's cost is dominated by the round trip to the model, so steps and tool calls track the clock. Tokens price the cheaper half.

**Does the loop escalate to a stronger model when it runs out?** No. It extends the budget one level once, and the model chosen at the start stays.

**Can I run it without a decision model?** The loop runs; intake does not. `cmd/bluecollar` starts a `low` task when intake is unavailable, and a host can do the same by handing the loop a routing decision of its own through `RunPlannedTurn`.
