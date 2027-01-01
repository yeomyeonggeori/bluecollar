//go:build llmeval

package intake

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/evaltest"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const catalogPathEnvironmentName = "BLUECOLLAR_SELECTION_BENCH_CATALOG"

type benchmarkCase struct {
	task          string
	expectedTools []string
}

var benchmarkCases = []benchmarkCase{
	{"지난주 근태 기록을 정리해서 알려줘", []string{"attendance_list"}},
	{"어제 출근 시간 잘못 찍힌 거 고쳐줘", []string{"attendance_update"}},
	{"우리 회사 근무시간 정책이 어떻게 되지", []string{"attendance_work_policy_get"}},
	{"내일 오후 3시에 팀 회의 잡아줘", []string{"event_add"}},
	{"이번 주 일정 뭐 있어", []string{"event_list"}},
	{"금요일 회의 취소해줘", []string{"event_delete"}},
	{"이번 달 휴가 신청 현황 확인", []string{"leave_list"}},
	{"내 연차 며칠 남았지", []string{"leave_balance"}},
	{"다음 주 월요일 연차 신청할게", []string{"leave_request"}},
	{"김샘플 님 휴가 신청 승인해줘", []string{"leave_decide"}},
	{"김샘플 님한테 회의록 보내줘", []string{"message_send"}},
	{"어제 공지 내용 뭐였지 찾아줘", []string{"message_search"}},
	{"우리 회사 거래처 목록 좀 보자", []string{"crm_organization_list"}},
	{"이 고객 건 수주 단계로 옮겨줘", []string{"crm_opportunity_move"}},
	{"신규 거래처 등록해줘", []string{"crm_organization_add"}},
	{"담당자 연락처 새로 추가해줘", []string{"crm_contact_add"}},
	{"그 거래 금액을 3천만원으로 고쳐줘", []string{"crm_opportunity_update"}},
	{"박예시 님을 회사에 초대해줘", []string{"person_invite"}},
	{"최견본 님 직책을 팀장으로 바꿔줘", []string{"person_update"}},
	{"우리 회사 직원 명단 보여줘", []string{"person_list"}},
	{"매주 월요일 아침에 주간보고 리마인더 돌려줘", []string{"schedule_create"}},
	{"그 반복 알림 그만해줘", []string{"schedule_cancel"}},
	{"받은 메일 중에 계약 관련된 것만 찾아줘", []string{"mail_message_search"}},
	{"받은편지함 메일 목록 보여줘", []string{"mail_message_list"}},
	{"이 메일 읽음 처리해줘", []string{"mail_message_mark"}},
	{"이번 주 할 일 목록 보여줘", []string{"task_list"}},
	{"이 업무 완료로 바꿔줘", []string{"task_update"}},
	{"새 업무 하나 등록해줘", []string{"task_add"}},
	{"개발팀에 김샘플 님 배치해줘", []string{"person_update"}},
	{"팀 목록 보여줘", []string{"team_list"}},
	{"새 조직 하나 만들어줘", []string{"team_add"}},
	{"회사 규정 문서 어디 있지 찾아줘", []string{"company_document_search"}},
	{"이 파일 회사 자료실에 올려줘", []string{"company_document_upload"}},
	{"올해 공휴일 등록해줘", []string{"company_holiday_add"}},
	{"우리 회사 이번 분기 매출 지표 기록해줘", []string{"company_metric_record"}},
	{"경쟁사 최근 소식 검색해봐", []string{"web_search"}},
	{"이 링크 내용 읽고 요약해줘", []string{"web_fetch"}},
	{"이 대화 알림 꺼줘", []string{"conversation_mute"}},
	{"내일 오후 2시 회의 잡고 참석자들한테 공지해줘", []string{"event_add", "message_send"}},
	{"지난주 근태 정리해서 김샘플 님한테 보내줘", []string{"attendance_list", "message_send"}},
	{"신규 거래처 등록하고 담당자도 같이 추가해줘", []string{"crm_organization_add", "crm_contact_add"}},
	{"이 링크 읽고 요약해서 업무로 등록해줘", []string{"web_fetch", "task_add"}},
	{"김샘플 님 휴가 신청 승인하고 본인한테 알려줘", []string{"leave_decide", "message_send"}},
	{"이번 주 일정이랑 할 일 같이 보여줘", []string{"event_list", "task_list"}},
	{"경쟁사 소식 검색해서 회사 자료실에 올려줘", []string{"web_search", "company_document_upload"}},
	{"이번 분기 매출 지표 기록하고 팀에 공유해줘", []string{"company_metric_record", "message_send"}},
	{"박예시 님 초대하고 개발팀으로 배치해줘", []string{"person_invite", "person_update"}},
	{"받은 메일에서 계약 건 찾아서 업무로 만들어줘", []string{"mail_message_search", "task_add"}},
	{"휴가 신청하고 팀장님한테 알려줘", []string{"leave_request", "message_send"}},
	{"그 거래 금액 수정하고 담당자한테 메일 보내줘", []string{"crm_opportunity_update", "mail_message_send"}},
	{"다음 주 일정 확인하고 공휴일도 등록해줘", []string{"event_list", "company_holiday_add"}},
	{"직원 명단 뽑아서 회사 자료실에 올려줘", []string{"person_list", "company_document_upload"}},
	{"이 업무 완료 처리하고 결과 공유해줘", []string{"task_update", "message_send"}},
	{"근무시간 정책 확인해서 직원들한테 공지해줘", []string{"attendance_work_policy_get", "message_send"}},
	{"거래처 목록 보고 새 거래 하나 등록해줘", []string{"crm_organization_list", "crm_opportunity_add"}},
	{"메일에서 일정 찾아서 캘린더에 넣어줘", []string{"mail_message_search", "event_add"}},
	{"회사 규정 문서 찾아서 신입한테 보내줘", []string{"company_document_search", "message_send"}},
	{"이 링크 읽고 거래처 정보 업데이트해줘", []string{"web_fetch", "crm_organization_update"}},
	{"경쟁사 조사해서 문서로 정리하고 팀에 공유해줘", []string{"web_search", "company_document_upload", "message_send"}},
	{"김샘플 님 휴가 승인하고 일정에 등록하고 본인한테 알려줘", []string{"leave_decide", "event_add", "message_send"}},
	{"지난주 근태 뽑아서 지표로 기록하고 보고해줘", []string{"attendance_list", "company_metric_record", "message_send"}},
	{"신규 거래처 등록하고 담당자 추가하고 첫 미팅도 잡아줘", []string{"crm_organization_add", "crm_contact_add", "event_add"}},
	{"메일에서 계약 건 찾아서 업무 만들고 담당자한테 알려줘", []string{"mail_message_search", "task_add", "message_send"}},
	{"고마워요", nil},
	{"ㅇㅋ", nil},
	{"수고하셨습니다", nil},
	{"네 알겠습니다", nil},
}

func catalogToolSet(t *testing.T) (*toolcontract.ToolSet, []string) {
	catalogPath := evaltest.RequireInput(t, catalogPathEnvironmentName, "point it at the generated capability-tools.json")
	document, errorValue := os.ReadFile(catalogPath)
	if errorValue != nil {
		t.Fatalf("read catalog: %v", errorValue)
	}
	var catalog struct {
		Tools []struct {
			Name            string `json:"name"`
			ModelName       string `json:"modelName"`
			Description     string `json:"description"`
			ModelVisibility string `json:"modelVisibility"`
		} `json:"tools"`
	}
	if errorValue := json.Unmarshal(document, &catalog); errorValue != nil {
		t.Fatalf("parse catalog: %v", errorValue)
	}
	toolNames := []string{}
	descriptionByName := map[string]string{}
	for _, tool := range catalog.Tools {
		if tool.ModelVisibility == "hidden" {
			continue
		}
		name := tool.ModelName
		if name == "" {
			name = tool.Name
		}
		toolNames = append(toolNames, name)
		descriptionByName[name] = tool.Description
	}
	sort.Strings(toolNames)
	toolSet := toolcontract.NewToolSet(toolNames)
	toolSet.AllowTestReplacement()
	for _, toolName := range toolNames {
		toolSet.RegisterBoundTool(toolcontract.BoundTool{
			Definition: toolcontract.ToolDefinition{
				ID:           "catalog:" + toolName,
				Name:         toolName,
				Description:  descriptionByName[toolName],
				Visibility:   toolcontract.ToolVisibilityModel,
				InputSchema:  json.RawMessage(`{"type":"object","properties":{}}`),
				OutputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
			},
			Availability: toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityAvailable},
			Handler: func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
				return toolcontract.ToolResult{}, nil
			},
		})
	}
	return toolSet, toolNames
}
