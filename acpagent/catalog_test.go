package acpagent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/bluecollar/turnclock"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func connectCatalogServer(t *testing.T, server *mcp.Server) (mcp.Transport, *mcp.ServerSession) {
	t.Helper()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	session, errorValue := server.Connect(t.Context(), serverTransport, nil)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	t.Cleanup(func() { session.Close() })
	return clientTransport, session
}

func TestACatalogThatArrivesInPagesIsReadToItsLastPage(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ServerOptions{PageSize: 2})
	for _, toolName := range []string{"account_read", "deal_move", "event_add", "message_send", "task_add"} {
		server.AddTool(&mcp.Tool{Name: toolName, InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		})
	}
	readNothing := func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return nil, errors.New("listing skills reads none of them")
	}
	for _, skillName := range []string{"crm", "mail", "office", "people", "weather"} {
		server.AddResource(&mcp.Resource{URI: agentcontract.SkillResourceURI(skillName), Name: skillName, Meta: agentcontract.SkillMeta(agentcontract.SkillInstruction{Name: skillName})}, readNothing)
	}
	server.AddResource(&mcp.Resource{URI: "file:///notes.md", Name: "notes"}, readNothing)
	transport, _ := connectCatalogServer(t, server)

	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	if len(opened.toolNames) != 5 || !opened.toolSet.IsRegistered("task_add") {
		t.Fatalf("a tool past the first page is one nobody can find or say is missing, got %v", opened.toolNames)
	}
	if len(opened.skills) != 5 {
		t.Fatalf("expected the skills of every page and nothing that is no skill, got %d", len(opened.skills))
	}
}

func TestCatalogPreservesStructuredResultsOnSuccessAndFailure(t *testing.T) {
	for _, isError := range []bool{false, true} {
		for _, hasStructuredContent := range []bool{false, true} {
			name := "success"
			if isError {
				name = "failure"
			}
			if hasStructuredContent {
				name += "_structured"
			}
			t.Run(name, func(t *testing.T) {
				verifyCatalogResult(t, isError, hasStructuredContent)
			})
		}
	}
}

func verifyCatalogResult(t *testing.T, isError bool, hasStructuredContent bool) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	structuredContent := map[string]any{"code": "account_unavailable", "attempts": float64(2)}
	server.AddTool(&mcp.Tool{Name: "account_read", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result := &mcp.CallToolResult{IsError: isError, Content: []mcp.Content{&mcp.TextContent{Text: "account response"}}}
			if hasStructuredContent {
				result.StructuredContent = structuredContent
			}
			return result, nil
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()
	if errorValue := opened.sessions[0].Ping(t.Context(), nil); errorValue != nil {
		t.Fatalf("successful initialization closed its session: %v", errorValue)
	}
	result, errorValue := opened.toolSet.Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: "account_read", Input: json.RawMessage(`{}`)})
	if errorValue != nil || result.Failed() != isError || result.ContentText() != "account response" {
		t.Fatalf("result semantics changed: %+v, %v", result, errorValue)
	}
	if isError && (result.Failure.Code != toolcontract.FailureCodes.OperationFailed.String() || result.Failure.Stage != "account_read") {
		t.Fatalf("failure identity changed: %+v", result.Failure)
	}
	if !hasStructuredContent && isError {
		if len(result.Output.Data) != 0 {
			t.Fatalf("text-only failure acquired data: %s", result.Output.Data)
		}
		return
	}
	var actual map[string]any
	if errorValue := json.Unmarshal(result.Output.Data, &actual); errorValue != nil {
		t.Fatalf("structured result was lost: %s, %v", result.Output.Data, errorValue)
	}
	expected := map[string]any{}
	if hasStructuredContent {
		expected = structuredContent
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("structured result changed: %v, expected %v", actual, expected)
	}
}

func TestCatalogInitializationFailureClosesEarlierSessions(t *testing.T) {
	for _, failureStage := range []string{"transport", "connect", "list"} {
		t.Run(failureStage, func(t *testing.T) {
			verifyCatalogFailureCleanup(t, failureStage)
		})
	}
}

func verifyCatalogFailureCleanup(t *testing.T, failureStage string) {
	t.Helper()
	firstServer := mcp.NewServer(&mcp.Implementation{Name: "first", Version: "1"}, nil)
	firstTransport, firstSession := connectCatalogServer(t, firstServer)
	expectedFailure := errors.New("catalog unavailable")
	secondServer := mcp.NewServer(&mcp.Implementation{Name: "second", Version: "1"}, nil)
	secondServer.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if failureStage == "connect" && method == "initialize" || failureStage == "list" && method == "tools/list" {
				return nil, expectedFailure
			}
			return next(ctx, method, request)
		}
	})
	secondTransport, secondSession := connectCatalogServer(t, secondServer)
	resolutionCount := 0
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}, {}}, func(acp.McpServer) (mcp.Transport, error) {
		resolutionCount++
		if resolutionCount == 1 {
			return firstTransport, nil
		}
		if failureStage == "transport" {
			return nil, expectedFailure
		}
		return secondTransport, nil
	})
	if opened != nil || errorValue == nil {
		t.Fatalf("initialization failure was hidden: %v, %v", opened, errorValue)
	}
	if !strings.Contains(errorValue.Error(), expectedFailure.Error()) {
		t.Fatalf("initialization failure changed: %v", errorValue)
	}
	assertCatalogSessionClosed(t, firstSession)
	if failureStage == "list" {
		assertCatalogSessionClosed(t, secondSession)
	}
}

func TestStructuredCatalogFailureReachesTheHostsLedger(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "note_write", InputSchema: map[string]any{"type": "object"}, Meta: mcp.Meta{toolcontract.MetaKeySideEffectClass: "state_change"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				IsError:           true,
				Content:           []mcp.Content{&mcp.TextContent{Text: "account unavailable"}},
				StructuredContent: map[string]any{"code": "account_unavailable", "attempts": float64(2)},
			}, nil
		})
	transport, _ := connectCatalogServer(t, server)
	host, _ := driveOneTurn(t, transport, &scriptedLanguageModel{contents: []string{
		`{"action":"continue","toolName":"note_write","toolInput":{}}`,
		`{"action":"fail","message":"account unavailable","reason":"account unavailable","goalSatisfied":false}`,
	}})
	for _, record := range host.keptLedger() {
		if record.Name != "tool.note_write.result" {
			continue
		}
		var observation struct {
			Output  toolcontract.ToolOutput   `json:"output"`
			Failure *toolcontract.ToolFailure `json:"failure"`
		}
		if errorValue := json.Unmarshal(record.Body, &observation); errorValue != nil {
			t.Fatal(errorValue)
		}
		if observation.Failure == nil || observation.Output.Content != "account unavailable" {
			t.Fatalf("failed call changed in the ledger: %+v", observation)
		}
		if string(observation.Output.Data) != `{"attempts":2,"code":"account_unavailable"}` {
			t.Fatalf("host ledger lost structured failure: %s", observation.Output.Data)
		}
		return
	}
	t.Fatal("host received no tool result event")
}

func assertCatalogSessionClosed(t *testing.T, session *mcp.ServerSession) {
	t.Helper()
	closed := make(chan struct{})
	go func() {
		session.Wait()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("failed catalog initialization left an MCP session open")
	}
}

func TestADescriptorReadsWhatTheToolDeclaresAboutItsApproval(t *testing.T) {
	tool := &mcp.Tool{Name: "event_delete", Meta: mcp.Meta{
		toolcontract.MetaKeySideEffectClass:     "destructive",
		toolcontract.MetaKeyRequiresApproval:    true,
		toolcontract.MetaKeyApprovalInputFields: []any{"eventHint", "reason"},
	}}

	descriptor := descriptorForTool(tool)

	if descriptor.SideEffectClass != "destructive" || !descriptor.RequiresApproval {
		t.Fatalf("the approval facts the tool declared were not read: %+v", descriptor)
	}
	if !reflect.DeepEqual(descriptor.ApprovalInputFields, []string{"eventHint", "reason"}) {
		t.Fatalf("the inputs that describe the action were not read: %v", descriptor.ApprovalInputFields)
	}
}

func TestAnImageAToolReturnedCanBeReloadedAfterTheRunIsReplayed(t *testing.T) {
	picture := []byte{0x89, 'P', 'N', 'G', 0x01, 0x02}
	devicePath := "/workspace/private/people/somebody/chart.png"
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: toolcontract.ImageReadToolName, InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var arguments struct{ Path string }
			if errorValue := json.Unmarshal(request.Params.Arguments, &arguments); errorValue != nil || arguments.Path != devicePath {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "no such file"}}}, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{Data: picture, MIMEType: "image/png", Meta: toolcontract.AttachmentMeta(toolcontract.FileAttachment{DevicePath: devicePath})},
			}}, nil
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()
	result, errorValue := opened.toolSet.Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: toolcontract.ImageReadToolName, Input: json.RawMessage(`{"path":"` + devicePath + `"}`)})
	if errorValue != nil || len(result.Attachments) != 1 {
		t.Fatalf("the image was dropped: %+v, %v", result, errorValue)
	}
	replayed := result.Attachments[0]
	replayed.ContentBase64 = ""

	reloaded, errorValue := opened.LoadImageContentBase64(t.Context(), "task-1", replayed.DevicePath)

	if errorValue != nil || reloaded != base64.StdEncoding.EncodeToString(picture) {
		t.Fatalf("the replayed image (%q) could not be reloaded: %q, %v", replayed.DevicePath, reloaded, errorValue)
	}
}

func TestAnImageIsReloadedThroughAToolTheModelIsNotOffered(t *testing.T) {
	picture := []byte{0x89, 'P', 'N', 'G', 0x01, 0x02}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "render", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	server.AddTool(&mcp.Tool{Name: toolcontract.ImageReadToolName, InputSchema: map[string]any{"type": "object"}, Meta: mcp.Meta{toolcontract.MetaKeyOfferedOnRequest: true}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: picture, MIMEType: "image/png"}}}, nil
	})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	reloaded, errorValue := opened.LoadImageContentBase64(t.Context(), "task-1", "render.png")

	if errorValue != nil || reloaded != base64.StdEncoding.EncodeToString(picture) {
		t.Fatalf("the agent reads an image back itself, so it does not matter that the model is not offered the tool: %q, %v", reloaded, errorValue)
	}
}

func TestAnImageAToolReturnsReachesTheModelAsAnImageAttachment(t *testing.T) {
	picture := []byte{0x89, 'P', 'N', 'G', 0x01, 0x02}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "image_read", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: "a chart"},
				&mcp.ImageContent{Data: picture, MIMEType: "image/png"},
			}}, nil
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	result, errorValue := opened.toolSet.Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: "image_read", Input: json.RawMessage(`{}`)})

	if errorValue != nil || len(result.Attachments) != 1 {
		t.Fatalf("the image was dropped: %+v, %v", result, errorValue)
	}
	attachment := result.Attachments[0]
	if attachment.ContentType != "image/png" || attachment.ContentBase64 != base64.StdEncoding.EncodeToString(picture) {
		t.Fatalf("the image changed on the way: %+v", attachment)
	}
	if result.ContentText() != "a chart" {
		t.Fatalf("the text beside the image changed: %q", result.ContentText())
	}
}

func TestAFileAToolDeliveredKeepsItsBytesSoTheLoopNeedsNoReadAccessToCheckIt(t *testing.T) {
	body := []byte("plane attachment body")
	devicePath := "/workspace/private/people/somebody/documents/note.txt"
	published := toolcontract.ToolResult{
		Output:      toolcontract.ToolOutput{Content: "delivered", Data: json.RawMessage(`{}`)},
		Attachments: []toolcontract.FileAttachment{{DevicePath: devicePath, Filename: "note.txt", ContentType: "text/plain", SizeBytes: int64(len(body))}},
	}
	descriptor := toolcontract.ToolDescriptor{Name: "file_deliver", ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "file_deliver", InputSchema: map[string]any{"type": "object"}, Meta: toolcontract.DescriptorMeta(descriptor)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: "delivered"},
					&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "file://" + devicePath, MIMEType: "text/plain", Blob: body, Meta: toolcontract.AttachmentMeta(published.Attachments[0])}},
				},
				Meta: toolcontract.ResultMeta(published),
			}, nil
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	result, errorValue := opened.toolSet.Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: "file_deliver", Input: json.RawMessage(`{}`)})

	if errorValue != nil || len(result.Attachments) != 1 || result.Attachments[0].ContentBase64 != base64.StdEncoding.EncodeToString(body) {
		t.Fatalf("the file arrived without its bytes: %+v, %v", result.Attachments, errorValue)
	}
}

func TestAToolResultTheHostDescribedArrivesWithItsEffectsAndFailure(t *testing.T) {
	published := toolcontract.ToolResult{
		Output:  toolcontract.ToolOutput{Content: "created task", Data: json.RawMessage(`{"taskID":"task-1"}`)},
		Effects: []toolcontract.ResourceEffect{{ObjectType: "task", Effect: "created", ID: "task-1"}},
	}
	descriptor := toolcontract.ToolDescriptor{Name: "task_add", ResultContract: &toolcontract.ToolResultContract{
		Schema:  json.RawMessage(`{"type":"object"}`),
		Effects: []toolcontract.ResourceEffectContract{{ObjectType: "task", Effect: "created", ResultField: "taskID", EffectIdentity: "id"}},
	}}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: "task_add", InputSchema: map[string]any{"type": "object"}, Meta: toolcontract.DescriptorMeta(descriptor)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "created task"}}, Meta: toolcontract.ResultMeta(published)}, nil
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	result, errorValue := opened.toolSet.Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: "task_add", Input: json.RawMessage(`{}`)})

	if errorValue != nil || len(result.Effects) != 1 || result.Effects[0].ID != "task-1" {
		t.Fatalf("the completion gate reads effects, and they were lost in transit: %+v, %v", result, errorValue)
	}
}

func TestAHiddenToolIsRegisteredButNotOfferedToTheModel(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	for _, descriptor := range []toolcontract.ToolDescriptor{
		{Name: "task_add", Visibility: toolcontract.ToolVisibilityModel},
		{Name: "ask_input", Visibility: toolcontract.ToolVisibilityInternal},
	} {
		server.AddTool(&mcp.Tool{Name: descriptor.Name, InputSchema: map[string]any{"type": "object"}, Meta: toolcontract.DescriptorMeta(descriptor)},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			})
	}
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	if !reflect.DeepEqual(opened.toolNames, []string{"task_add"}) {
		t.Fatalf("a tool the host keeps hidden is the loop's to call, not the model's, got %v", opened.toolNames)
	}
	result, errorValue := opened.toolSet.AllowingInternalTool("ask_input").Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: "ask_input", Input: json.RawMessage(`{}`)})
	if errorValue != nil || result.Failed() {
		t.Fatalf("the loop has to reach the hidden tool it calls on the model's behalf: %+v, %v", result, errorValue)
	}
}

func openHostedTool(t *testing.T, descriptor toolcontract.ToolDescriptor, published toolcontract.ToolResult) *catalog {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: descriptor.Name, InputSchema: map[string]any{"type": "object"}, Meta: toolcontract.DescriptorMeta(descriptor)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: published.Failed(), Content: []mcp.Content{&mcp.TextContent{Text: published.ContentText()}}, Meta: toolcontract.ResultMeta(published)}, nil
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	t.Cleanup(opened.Close)
	return opened
}

func TestAResultTheHostAlreadyCheckedIsNotCheckedAgainstTheSchemaItDescribes(t *testing.T) {
	descriptor := toolcontract.ToolDescriptor{Name: "host_update", ResultContract: &toolcontract.ToolResultContract{
		Schema: json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"}},"additionalProperties":false}`),
	}}
	deferred := toolcontract.ToolSuccessData("scheduled for tonight", json.RawMessage(`{"scheduleID":"schedule-1"}`))

	result, errorValue := openHostedTool(t, descriptor, deferred).toolSet.Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: "host_update", Input: json.RawMessage(`{}`)})

	if errorValue != nil || result.Failed() {
		t.Fatalf("the host answered for the call, got %+v, %v", result, errorValue)
	}
}

func TestACallTheHostHeldForApprovalParksTheRunTheAgentHolds(t *testing.T) {
	held := toolcontract.ToolFailureResult(toolcontract.FailureUnknown, toolcontract.FailureCodes.InteractionRequired, "approval", "waiting for the requester")
	held.Failure.RequiresApproval = true
	opened := openHostedTool(t, toolcontract.ToolDescriptor{Name: "message_send", ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}}, held)
	taskRuns := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
	taskRun := taskRuns.CreateTaskRunWithOrigin("person-1", taskstate.TaskRunOrigin{}, "send it")
	taskRuns.AdvanceTaskRun(taskRun.TaskRunID, "default")
	opened.parking.taskRuns = taskRuns

	opened.toolSet.Invoke(toolcontract.WithTaskRunID(t.Context(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: "message_send", Input: json.RawMessage(`{}`)})

	parked, _ := taskRuns.FindTaskRun(taskRun.TaskRunID)
	if parked.Status != agentcontract.TaskStatusWaitingApproval {
		t.Fatalf("the loop ends its turn on a run that waits, and cannot see the host's store, got %q", parked.Status)
	}
}

func TestACallTheHostRefusedDoesNotParkTheRun(t *testing.T) {
	refused := toolcontract.ToolFailureResult(toolcontract.FailureUnknown, toolcontract.FailureCodes.PolicyBlocked, "approval", "the requester declined")
	opened := openHostedTool(t, toolcontract.ToolDescriptor{Name: "message_send", ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}}, refused)
	taskRuns := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
	taskRun := taskRuns.CreateTaskRunWithOrigin("person-1", taskstate.TaskRunOrigin{}, "send it")
	taskRuns.AdvanceTaskRun(taskRun.TaskRunID, "default")
	opened.parking.taskRuns = taskRuns

	opened.toolSet.Invoke(toolcontract.WithTaskRunID(t.Context(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: "message_send", Input: json.RawMessage(`{}`)})

	notParked, _ := taskRuns.FindTaskRun(taskRun.TaskRunID)
	if notParked.Status == agentcontract.TaskStatusWaitingApproval {
		t.Fatalf("a refusal is an answer, not a wait, got %q", notParked.Status)
	}
}

func TestAQuestionTheHostAskedParksTheRunTheAgentHoldsForTheAnswer(t *testing.T) {
	asked := toolcontract.ToolSuccessData("which room?", json.RawMessage(`{"status":"waiting_user_input"}`))
	opened := openHostedTool(t, toolcontract.ToolDescriptor{Name: toolcontract.AskInputToolName, ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}}, asked)
	taskRuns := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
	taskRun := taskRuns.CreateTaskRunWithOrigin("person-1", taskstate.TaskRunOrigin{}, "book a room")
	taskRuns.AdvanceTaskRun(taskRun.TaskRunID, "default")
	opened.parking.taskRuns = taskRuns

	opened.toolSet.Invoke(toolcontract.WithTaskRunID(t.Context(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: toolcontract.AskInputToolName, Input: json.RawMessage(`{}`)})

	parked, _ := taskRuns.FindTaskRun(taskRun.TaskRunID)
	if parked.Status != agentcontract.TaskStatusWaitingUserInput || parked.FailureReason != "which room?" {
		t.Fatalf("the loop checks its own store to learn that the question is out, got %q %q", parked.Status, parked.FailureReason)
	}
}

func TestAnAnswerTheHostAlreadyHasDoesNotParkTheRun(t *testing.T) {
	answered := toolcontract.ToolSuccessData("The requester chose: room A", json.RawMessage(`{"status":"answered","answer":"room A"}`))
	opened := openHostedTool(t, toolcontract.ToolDescriptor{Name: toolcontract.AskInputToolName, ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}}, answered)
	taskRuns := taskstate.NewTaskRunService(taskstate.NewTaskEventService())
	taskRun := taskRuns.CreateTaskRunWithOrigin("person-1", taskstate.TaskRunOrigin{}, "book a room")
	taskRuns.AdvanceTaskRun(taskRun.TaskRunID, "default")
	opened.parking.taskRuns = taskRuns

	opened.toolSet.Invoke(toolcontract.WithTaskRunID(t.Context(), taskRun.TaskRunID), toolcontract.ToolInvocation{ToolName: toolcontract.AskInputToolName, Input: json.RawMessage(`{}`)})

	notParked, _ := taskRuns.FindTaskRun(taskRun.TaskRunID)
	if notParked.Status == agentcontract.TaskStatusWaitingUserInput {
		t.Fatalf("a question answered in the thread leaves the run going, got %q", notParked.Status)
	}
}

func TestAToolOfferedOnRequestIsRegisteredForSelectionButNotPinnedToTheTurn(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	handler := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ran"}}}, nil
	}
	server.AddTool(&mcp.Tool{Name: "event_add", InputSchema: map[string]any{"type": "object"}}, handler)
	server.AddTool(&mcp.Tool{Name: "message_send", InputSchema: map[string]any{"type": "object"}, Meta: mcp.Meta(toolcontract.DescriptorMeta(toolcontract.ToolDescriptor{Name: "message_send", IsOfferedOnRequest: true}))}, handler)
	transport, _ := connectCatalogServer(t, server)

	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	if !reflect.DeepEqual(opened.toolNames, []string{"event_add"}) {
		t.Fatalf("only a tool the host preloads is pinned to every turn, got %v", opened.toolNames)
	}
	if _, isRegistered := opened.toolSet.ToolDefinition("message_send"); !isRegistered {
		t.Fatal("a tool offered on request has to be registered, or the router cannot choose it")
	}
}

func TestACatalogCallCarriesEveryRecordNoEarlierCallCarried(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	carriedPerCall := [][]agentcontract.LedgerRecord{}
	server.AddTool(&mcp.Tool{Name: "note_write", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			carried := []agentcontract.LedgerRecord{}
			encoded, _ := json.Marshal(request.Params.Meta[agentcontract.LedgerMetaKey])
			_ = json.Unmarshal(encoded, &carried)
			carriedPerCall = append(carriedPerCall, carried)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "note written"}}}, nil
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()
	callContext := toolcontract.WithTaskRunID(t.Context(), "run-1")
	writeThenCall := func(eventNames ...string) {
		for _, eventName := range eventNames {
			opened.ledger.send(taskstate.RawTurnEvent{TaskRunID: "run-1", Name: eventName, Body: `{}`})
		}
		if _, errorValue := opened.toolSet.Invoke(callContext, toolcontract.ToolInvocation{ToolName: "note_write", Input: json.RawMessage(`{}`)}); errorValue != nil {
			t.Fatal(errorValue)
		}
	}

	writeThenCall("agent.instructions_loaded", "llm.call", "tool.note_write.requested")
	writeThenCall("tool.note_write.result", "llm.call", "tool.note_write.requested")

	positionsPerCall := [][]int{}
	for _, carried := range carriedPerCall {
		positions := []int{}
		for _, record := range carried {
			positions = append(positions, record.Position)
		}
		positionsPerCall = append(positionsPerCall, positions)
	}
	if !reflect.DeepEqual(positionsPerCall, [][]int{{1, 2, 3}, {4, 5, 6}}) {
		t.Fatalf("the host acts on a call the moment it arrives, so the call has to bring every record written before it that no earlier call brought, got positions %v", positionsPerCall)
	}
}

func TestTheTimeAHostHoldsACallForThePersonIsNotTheTurnsWork(t *testing.T) {
	const turnWork = 50 * time.Millisecond
	const personAnswersAfter = 4 * turnWork
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	descriptor := toolcontract.ToolDescriptor{Name: "dataroom_link_add", RequiresApproval: true, IsHostGated: true, ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}}
	server.AddTool(&mcp.Tool{Name: descriptor.Name, InputSchema: map[string]any{"type": "object"}, Meta: toolcontract.DescriptorMeta(descriptor)},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case <-time.After(personAnswersAfter):
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "link created"}}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()
	turnContext, cancelTurn := turnclock.WithActiveBudget(turnclock.With(t.Context(), turnclock.New()), time.Now(), turnWork)
	defer cancelTurn()

	result, errorValue := opened.toolSet.Invoke(turnContext, toolcontract.ToolInvocation{ToolName: descriptor.Name, Input: json.RawMessage(`{}`)})

	if errorValue != nil || result.Failed() || result.ContentText() != "link created" {
		t.Fatalf("the person's answer came after the turn's work budget had run out on the wait, got %+v, %v", result, errorValue)
	}
	if turnContext.Err() != nil {
		t.Fatalf("the turn ended while the host held its call: %v", turnContext.Err())
	}
}

func TestTheHostBoundsTheCatalogCallsItExecutes(t *testing.T) {
	const declaredBudget = 50 * time.Millisecond
	const personAnswersAfter = 4 * declaredBudget
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	descriptor := toolcontract.ToolDescriptor{Name: "message_send", RequiresApproval: true, IsHostGated: true, TimeoutMS: int(declaredBudget / time.Millisecond), ResultContract: &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}}
	server.AddTool(&mcp.Tool{Name: descriptor.Name, InputSchema: map[string]any{"type": "object"}, Meta: toolcontract.DescriptorMeta(descriptor)},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case <-time.After(personAnswersAfter):
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "message sent"}}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	transport, _ := connectCatalogServer(t, server)
	opened, errorValue := openCatalog(t.Context(), []acp.McpServer{{}}, func(acp.McpServer) (mcp.Transport, error) { return transport, nil })
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	defer opened.Close()

	result, errorValue := opened.toolSet.Invoke(t.Context(), toolcontract.ToolInvocation{ToolName: descriptor.Name, Input: json.RawMessage(`{}`)})

	if errorValue != nil || result.Failed() || result.ContentText() != "message sent" {
		t.Fatalf("the host holds its own budget around the handler, after the person answers; the harness timing the whole call counts the person's wait, got %+v, %v", result, errorValue)
	}
}
