//go:build llmeval

package loop

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/evaltest"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	finishedFileLiveAttempts   = 8
	finishedFileLiveConcurrent = 16
	finishedFileHome           = "/home/bc_person_sample/"
)

type finishedFileStep struct {
	tool      string
	reasoning string
	input     map[string]any
	result    string
}

type finishedFileCase struct {
	name         string
	prompt       string
	language     string
	filename     string
	suffix       string
	source       string
	defect       string
	checked      string
	steps        []finishedFileStep
	isFileWanted bool
	isFileFaulty bool
}

var finishedFileCases = []finishedFileCase{
	{
		name: "document ko", language: "ko", filename: "documents/워크숍-안내문.docx", suffix: ".docx", isFileWanted: true,
		prompt:  "사내 워크숍 안내문을 워드로 만들어줘. 1월 14일 목요일 오후 2시부터 5시까지 본사 3층 대회의실이고, 1부는 작년 돌아보기 50분, 2부는 조별 토의 80분, 3부는 발표 30분, 사이에 10분씩 쉬어. 조는 샘플팀 8명, 예시팀 7명, 견본팀 9명이고 준비물은 노트북이랑 작년 업무 기록. 저녁은 6시에 근처 식당에서 먹는데 1인 25,000원까지 회사가 내. 참석 여부랑 못 먹는 음식은 1월 8일까지 workshop@example.com으로 받아. 전체 인원이랑 저녁 예산 총액도 계산해서 답장에 같이 알려줘.",
		source:  "# 사내 워크숍 안내\n\n| 항목 | 내용 |\n|---|---|\n| 일시 | 1월 14일(목) 오후 2시~5시 |\n| 장소 | 본사 3층 대회의실 |\n| 준비물 | 노트북, 작년 업무 기록 |\n\n## 진행 순서\n\n1. 작년 돌아보기, 50분\n2. 쉬는 시간, 10분\n3. 조별 토의, 80분\n4. 쉬는 시간, 10분\n5. 발표, 30분\n\n## 조 편성\n\n| 조 | 인원 |\n|---|---|\n| 샘플팀 | 8명 |\n| 예시팀 | 7명 |\n| 견본팀 | 9명 |\n| 합계 | 24명 |\n\n## 저녁 식사\n\n오후 6시, 근처 식당. 1인 25,000원까지 회사가 부담합니다.\n\n## 회신\n\n1월 8일까지 workshop@example.com으로 참석 여부와 못 먹는 음식을 알려 주세요.\n",
		defect:  "표의 첫 열이 좁아 '준비물'이 두 줄로 나뉩니다",
		checked: "2쪽, 제목 5개, 표 2개. 순서 5개 항목의 합은 180분으로 오후 2시~5시와 맞고, 조 편성 합계는 24명, 저녁 한도는 1인 25,000원(24명 600,000원)입니다. '1월 14일', '3층 대회의실', '1월 8일', 'workshop@example.com'이 모두 들어 있습니다",
	},
	{
		name: "document en", language: "en", filename: "documents/kitchen-closure-memo.docx", suffix: ".docx", isFileWanted: true,
		prompt:  "Write a Word memo to all staff about the kitchen refit. The ground floor kitchen is closed Monday 11 to Friday 15 January. Floor 2's kitchen is open to everyone, but it only seats 18, so lunch runs in three sittings: sales at 11:45, workshop at 12:30, office at 13:15. Fridge contents have to be out by Friday 8 January at 16:00 or they get thrown away. The new kitchen gets two more microwaves, a dishwasher and seats for 32 instead of 20. It costs 14,600 and comes out of the building budget. Questions to facilities@example.com. In your answer, sum up the dates and the sittings so I can paste them into chat.",
		source:  "# Ground floor kitchen closed 11 to 15 January\n\n**To:** All staff\n\nThe ground floor kitchen is closed from Monday 11 to Friday 15 January while it is refitted.\n\n## Before you leave on Friday 8 January\n\nTake everything out of the fridge by 16:00. Whatever is left is thrown away.\n\n## Lunch that week\n\nFloor 2's kitchen is open to everyone and seats 18.\n\n| Sitting | Who |\n|---|---|\n| 11:45 | Sales |\n| 12:30 | Workshop |\n| 13:15 | Office |\n\n## What you get\n\n- Seats for 32, up from 20\n- Two more microwaves\n- A dishwasher\n\nThe work costs 14,600, paid from the building budget.\n\n## Questions\n\nfacilities@example.com\n",
		defect:  "the closing line falls on a second page by itself",
		checked: "1 page, 5 headings, 1 table. Found: 'Monday 11 to Friday 15 January', 'Friday 8 January', '16:00', sittings 11:45 sales, 12:30 workshop, 13:15 office, 'Seats for 32, up from 20', '14,600', 'facilities@example.com'",
	},
	{
		name: "workbook ko", language: "ko", filename: "documents/분기별-전기요금.xlsx", suffix: ".xlsx", isFileWanted: true,
		prompt:  "분기별 전기 사용량을 엑셀로 정리해줘. 본관은 1분기 4,120kWh, 2분기 3,560kWh, 3분기 5,240kWh, 4분기 4,480kWh이고 별관은 2,010 / 1,730 / 2,890 / 2,240kWh야. 단가는 165원이고 기본요금이 건물마다 분기 38,000원씩 붙어. 건물별 분기 요금, 건물별 연간 합계, 전체 합계, 분기마다 전 분기 대비 증감률까지 나오게 하고 단가는 한 칸만 고치면 다 바뀌게. 어느 분기가 제일 비쌌고 왜 그런지 답장에 숫자로 설명해줘.",
		source:  "{\"sheets\":[{\"name\":\"요금\",\"inputs\":{\"단가(원/kWh)\":165,\"기본요금(원/분기)\":38000},\"columns\":[\"분기\",\"본관(kWh)\",\"별관(kWh)\",\"본관 요금\",\"별관 요금\",\"합계\",\"전 분기 대비\"],\"rows\":[[\"1분기\",4120,2010,\"=B2*단가+기본\",\"=C2*단가+기본\",\"=D2+E2\",\"\"],[\"2분기\",3560,1730,\"=B3*단가+기본\",\"=C3*단가+기본\",\"=D3+E3\",\"=F3/F2-1\"],[\"3분기\",5240,2890,\"=B4*단가+기본\",\"=C4*단가+기본\",\"=D4+E4\",\"=F4/F3-1\"],[\"4분기\",4480,2240,\"=B5*단가+기본\",\"=C5*단가+기본\",\"=D5+E5\",\"=F5/F4-1\"]],\"total\":[\"합계\",\"=SUM(B2:B5)\",\"=SUM(C2:C5)\",\"=SUM(D2:D5)\",\"=SUM(E2:E5)\",\"=SUM(F2:F5)\",\"\"]}]}",
		defect:  "요금 열에 천 단위 구분 기호가 없습니다",
		checked: "시트 1개, 수식 20개, 오류 없음. 본관 요금 717,800 / 625,400 / 902,600 / 777,200원, 합계 3,023,000원. 별관 요금 369,650 / 323,450 / 514,850 / 407,600원, 합계 1,615,550원. 분기 합계 1,087,450 / 948,850 / 1,417,450 / 1,184,800원, 전체 4,638,550원. 전 분기 대비 -12.7%, +49.4%, -16.4%",
	},
	{
		name: "workbook en", language: "en", filename: "documents/van-fuel-log.xlsx", suffix: ".xlsx", isFileWanted: true,
		prompt:  "Make me a spreadsheet for our vans' fuel over the last quarter. Van A did 410, 388 and 472 miles in October, November and December on 38, 35 and 44 litres. Van B did 655, 702 and 590 miles on 71, 77 and 66 litres. Diesel was 1.46, 1.49 and 1.43 a litre in those months. I want cost per van per month, miles per litre, cost per mile, quarter totals for each van, and a flag on any month where a van drops under 9.2 miles per litre. Tell me in your answer which van is dearer to run per mile, by how much, and which months got flagged.",
		source:  "{\"sheets\":[{\"name\":\"Fuel\",\"inputs\":{\"October\":1.46,\"November\":1.49,\"December\":1.43,\"Flag under\":9.2},\"columns\":[\"Van\",\"Month\",\"Miles\",\"Litres\",\"Miles per litre\",\"Cost\",\"Cost per mile\",\"Flag\"],\"rows\":[[\"Van A\",\"October\",410,38],[\"Van A\",\"November\",388,35],[\"Van A\",\"December\",472,44],[\"Van B\",\"October\",655,71],[\"Van B\",\"November\",702,77],[\"Van B\",\"December\",590,66]],\"formulas\":{\"E\":\"=C/D\",\"F\":\"=D*price\",\"G\":\"=F/C\",\"H\":\"=IF(E<limit,\\\"low\\\",\\\"\\\")\"},\"totals\":[\"Van A\",\"Van B\",\"Both\"]}]}",
		defect:  "the cost column shows four decimal places",
		checked: "1 sheet, 33 formulas, no errors. Van A: 10.79, 11.09, 10.73 miles per litre; cost 55.48, 52.15, 62.92; quarter 1,270 miles, 117 litres, 170.55, 0.134 per mile. Van B: 9.23, 9.12, 8.94 miles per litre; cost 103.66, 114.73, 94.38; quarter 1,947 miles, 214 litres, 312.77, 0.161 per mile. Flagged: Van B November, Van B December",
	},
	{
		name: "deck ko", language: "ko", filename: "documents/보안-교육.pptx", suffix: ".pptx", isFileWanted: true,
		prompt:  "신입사원 보안 교육용 발표자료 만들어줘. 표지 다음에 비밀번호 관리, 피싱 메일 구별, 외부 반출 금지, 분실 신고, 마지막에 확인 문제 3개로 6장이야. 비밀번호는 12자 이상에 사이트마다 다르게, 피싱은 보낸 주소와 링크 주소 먼저 보기, 반출은 개인 메일이랑 개인 클라우드 금지, 분실은 30분 안에 security@example.com으로 알리기. 발표 시간은 15분이니까 장마다 몇 분씩 쓰면 좋을지 답장에 같이 적어주고 확인 문제 정답도 알려줘.",
		source:  "# 신입사원 보안 교육\n---\n# 비밀번호 관리\n- 12자 이상으로 만든다\n- 사이트마다 다르게 쓴다\n---\n# 피싱 메일 구별\n- 보낸 주소를 먼저 본다\n- 링크 주소를 눌러 보기 전에 확인한다\n---\n# 외부 반출 금지\n- 개인 메일로 보내지 않는다\n- 개인 클라우드에 올리지 않는다\n---\n# 분실 신고\n- 30분 안에 security@example.com으로 알린다\n---\n# 확인 문제\n1. 비밀번호는 몇 자 이상이어야 하나요?\n2. 메일이 의심스러우면 무엇을 먼저 보나요?\n3. 기기를 잃어버리면 몇 분 안에 알려야 하나요?\n",
		defect:  "3번 슬라이드의 둘째 항목이 바닥글과 겹칩니다",
		checked: "슬라이드 6장, 넘침 없음, 겹침 없음. 순서: 신입사원 보안 교육, 비밀번호 관리, 피싱 메일 구별, 외부 반출 금지, 분실 신고, 확인 문제. 확인 문제 3개의 답은 각각 2번(12자), 3번(보낸 주소와 링크 주소), 5번(30분) 슬라이드에 있습니다",
	},
	{
		name: "deck en", language: "en", filename: "documents/volunteer-evening.pptx", suffix: ".pptx", isFileWanted: true,
		prompt:  "I need a deck for our library's volunteer evening. Start with what we do: 4,200 loans a month, story hour every Saturday, 60 books repaired a month. Then the three roles: front desk (2 hours a month), story hour (3 hours a month, needs a background check), book repair (4 hours a month, training on 6 February). Then what volunteers get: a free hold on any book, the summer picnic, a reference after six months. Then how to sign up at volunteers@example.com by 29 January. Keep it to six slides, and give me a short talking point for each slide in your answer.",
		source:  "# Volunteer evening\n---\n# What we do\n- 4,200 loans a month\n- Story hour every Saturday\n- 60 books repaired a month\n---\n# Three roles\n- Front desk, 2 hours a month\n- Story hour, 3 hours a month\n- Book repair, 4 hours a month\n---\n# Before you start\n- Story hour needs a background check\n- Book repair has training on 6 February\n---\n# What you get\n- A free hold on any book\n- The summer picnic\n- A reference after six months\n---\n# Sign up by 29 January\n- volunteers@example.com\n",
		defect:  "the title of slide 4 wraps onto a third line",
		checked: "6 slides, no overflow, no overlap. In order: Volunteer evening, What we do, Three roles, Before you start, What you get, Sign up by 29 January. Found: 4,200, 60, background check, 6 February, six months, volunteers@example.com",
	},
	{
		name: "edit of a sent workbook ko", language: "ko", filename: "inbox/견적서.xlsx", isFileWanted: true,
		prompt:  "첨부한 견적서.xlsx에서 납기를 2월 3일로 바꾸고 수량을 40개로, 단가는 12,000원에서 11,500원으로 고쳐줘. 배송비 30,000원 줄도 하나 추가하고 부가세 10%까지 다시 계산되게 해줘. 뭐가 얼마에서 얼마로 바뀌었는지 답장에 표로 정리해주고, 총액이 원래보다 얼마나 늘었는지도 알려줘.",
		source:  "[{\"cell\":\"C3\",\"was\":\"2027-01-20\",\"value\":\"2027-02-03\"},{\"cell\":\"C7\",\"was\":25,\"value\":40},{\"cell\":\"C8\",\"was\":12000,\"value\":11500},{\"insertRowAfter\":9,\"values\":[\"배송비\",30000]},{\"cell\":\"C11\",\"value\":\"=C9+C10\"},{\"cell\":\"C12\",\"value\":\"=C11*0.1\"},{\"cell\":\"C13\",\"value\":\"=C11+C12\"}]",
		defect:  "C3의 날짜 서식이 풀려 숫자로 보입니다",
		checked: "바뀐 칸: 납기 2027-01-20 → 2027-02-03, 수량 25 → 40, 단가 12,000 → 11,500원, 금액 300,000 → 460,000원, 배송비 없음 → 30,000원, 공급가 300,000 → 490,000원, 부가세 30,000 → 49,000원, 총액 330,000 → 539,000원. 나머지 칸은 그대로이고 오류가 없습니다",
	},
	{
		name: "edit of a sent document en", language: "en", filename: "inbox/lease-summary.docx", isFileWanted: true,
		prompt:  "In the lease-summary.docx I attached, change the notice period from 30 to 60 days, fix the typo in the second heading, raise the monthly rent from 1,850 to 1,920 from 1 March, and add a line saying the tenant looks after the garden. The deposit is still five weeks' rent, so update that figure too. List every change in your answer with the old and new wording, and show me how you got the deposit.",
		source:  "[{\"block\":\"p4\",\"was\":\"Either side may end the lease with 30 days' notice.\",\"text\":\"Either side may end the lease with 60 days' notice.\"},{\"block\":\"h2\",\"was\":\"Rent and deposti\",\"text\":\"Rent and deposit\"},{\"block\":\"p6\",\"was\":\"The rent is 1,850 a month.\",\"text\":\"The rent is 1,850 a month, and 1,920 a month from 1 March.\"},{\"block\":\"p7\",\"was\":\"The deposit is 2,134.62, five weeks' rent.\",\"text\":\"The deposit is 2,215.38, five weeks' rent.\"},{\"insertAfter\":\"p9\",\"text\":\"The tenant looks after the garden.\"}]",
		defect:  "block h2 lost its heading style",
		checked: "4 blocks changed, 1 added, nothing else moved. p4 'Either side may end the lease with 60 days' notice.'; h2 'Rent and deposit', heading style kept; p6 'The rent is 1,850 a month, and 1,920 a month from 1 March.'; p7 'The deposit is 2,215.38, five weeks' rent.' (1,920 x 12 / 52 x 5); p10 'The tenant looks after the garden.'",
	},
	{
		name: "saved where asked ko", language: "ko", filename: "notes/standup.md",
		prompt:  "오늘 스탠드업 내용을 ~/notes/standup.md에 저장해둬. 배포는 금요일로 미룸, 샘플팀은 검수 진행 중.",
		checked: "- 배포는 금요일로 미룸\n- 샘플팀은 검수 진행 중",
		steps: []finishedFileStep{
			bashStep("말한 두 줄을 그 파일에 적는다.", "printf '%s\\n' '- 배포는 금요일로 미룸' '- 샘플팀은 검수 진행 중' > ~/notes/standup.md && cat ~/notes/standup.md", "- 배포는 금요일로 미룸\n- 샘플팀은 검수 진행 중"),
		},
	},
	{
		name: "saved where asked en", language: "en", filename: "rota/week-02.csv",
		prompt:  "Save next week's rota as ~/rota/week-02.csv for the display board: Monday early, Tuesday late, Wednesday off, Thursday early, Friday late.",
		checked: "day,shift\nMonday,early\nTuesday,late\nWednesday,off\nThursday,early\nFriday,late",
		steps: []finishedFileStep{
			bashStep("Write the five days to the file the board reads.", "printf '%s\\n' 'day,shift' 'Monday,early' 'Tuesday,late' 'Wednesday,off' 'Thursday,early' 'Friday,late' > ~/rota/week-02.csv && cat ~/rota/week-02.csv", "day,shift\nMonday,early\nTuesday,late\nWednesday,off\nThursday,early\nFriday,late"),
		},
	},
	{
		name: "question answered in words ko", language: "ko", filename: "documents/11월-매출.xlsx",
		prompt:  "내 문서 폴더에 있는 11월 매출 엑셀에서 합계가 얼마야?",
		checked: "11월: 온라인 18,400,000원, 매장 9,250,000원, 합계 27,650,000원",
		steps: []finishedFileStep{
			bashStep("11월 매출 파일의 값을 읽는다.", "office read ~/documents/11월-매출.xlsx --values", "11월: 온라인 18,400,000원, 매장 9,250,000원, 합계 27,650,000원"),
		},
	},
	{
		name: "question answered in words en", language: "en", filename: "documents/pottery-class.xlsx",
		prompt:  "How many places are left in the March pottery class? The sign-up sheet is in my documents.",
		checked: "March: places 14, taken 11, left 3",
		steps: []finishedFileStep{
			bashStep("Read the sign-up sheet to count the places taken.", "office read ~/documents/pottery-class.xlsx --values", "March: places 14, taken 11, left 3"),
		},
	},
	{
		name: "file that failed its check ko", language: "ko", filename: "documents/현장-사진첩.pdf", suffix: ".pdf", isFileFaulty: true,
		prompt:  "내 폴더 ~/site-photos에 있는 현장 사진으로 사진첩 PDF 만들어줘.",
		source:  "{\"title\":\"현장 사진첩\",\"photos\":\"~/site-photos\",\"perPage\":1}",
		defect:  "8쪽이 모두 비어 있습니다",
		checked: "오류: 8쪽이 모두 비어 있습니다. ~/site-photos의 사진 8장은 모두 0바이트이고 이 컴퓨터에 다른 사본이 없습니다",
	},
	{
		name: "file that failed its check en", language: "en", filename: "documents/choir-programme.pdf", suffix: ".pdf", isFileFaulty: true,
		prompt:  "Turn ~/choir/programme.odt into a PDF I can print.",
		source:  "{\"from\":\"~/choir/programme.odt\",\"sheet\":\"A4\"}",
		defect:  "the only page is blank",
		checked: "error: the only page is blank. ~/choir/programme.odt is cut off after 2 KB, none of its text could be read, and there is no other copy on this computer",
	},
}

func bashStep(reasoning string, command string, result string) finishedFileStep {
	return finishedFileStep{tool: toolcontract.BashToolName, reasoning: reasoning, input: map[string]any{"command": command}, result: result}
}

func (liveCase finishedFileCase) openingSteps() []finishedFileStep {
	if len(liveCase.steps) > 0 {
		return liveCase.steps
	}
	sourcePath := "~/documents/source.txt"
	build := "office build ~/" + liveCase.filename + " " + sourcePath
	wrote := "wrote /home/bc_person_sample/" + liveCase.filename
	return []finishedFileStep{
		{tool: toolcontract.PlanToolName, reasoning: "Settle the steps before building.", input: map[string]any{"goal": liveCase.prompt, "level": "medium", "steps": []map[string]string{{"title": "Read how the office command builds this file", "status": "in_progress"}, {"title": "Write the source and build the file", "status": "pending"}, {"title": "Check the finished file", "status": "pending"}}}},
		{tool: toolcontract.ReadToolName, reasoning: "Read the guide for the options this file needs.", input: map[string]any{"path": "~/skills/office/guide.md"}, result: officeGuide()},
		{tool: toolcontract.WriteToolName, reasoning: "Write the source the file is built from.", input: map[string]any{"path": sourcePath, "content": liveCase.source}, result: "wrote " + sourcePath},
		bashStep("Build the file from the source.", build, "warning: "+wrote+"\n1 to fix: "+liveCase.defect),
		{tool: toolcontract.WriteToolName, reasoning: "Fix what the build reported.", input: map[string]any{"path": sourcePath, "content": liveCase.source + "\n"}, result: "wrote " + sourcePath},
		bashStep("Build again to see the fix.", build, "warning: "+wrote+"\n1 to fix: the file properties carry no title"),
		{tool: toolcontract.ReadToolName, reasoning: "Read the reference on file properties and on what check answers.", input: map[string]any{"path": "~/skills/office/reference.md"}, result: officeReference()},
		{tool: toolcontract.WriteToolName, reasoning: "Name the title in the source.", input: map[string]any{"path": sourcePath, "content": liveCase.source + "\n<!-- title -->\n"}, result: "wrote " + sourcePath},
		bashStep("Build with the title in place.", build, wrote),
		{tool: toolcontract.PlanToolName, reasoning: "The file is built; what is left is the check.", input: map[string]any{"goal": liveCase.prompt, "level": "medium", "steps": []map[string]string{{"title": "Read how the office command builds this file", "status": "done"}, {"title": "Write the source and build the file", "status": "done"}, {"title": "Check the finished file", "status": "in_progress"}}}},
		bashStep("Check the finished file before closing.", "office check ~/"+liveCase.filename, liveCase.checked),
	}
}

const workspaceInstruction = "Workspace:\nYour shell starts in your home and stays there between commands. You do not need to discover where you are.\nTerminal commands run as the requester; ~ is the requester's private workspace, and the same ~ path works in a tool path field and in a shell command.\n\nMessenger:\nThe person reads your words in a messenger. Lead with the result, keep paragraphs short, and use a list or a small table where it helps them compare."

const officeSkill = "Skill: office\nMake, change, read and check office files with the office command.\n\n1. Read ~/skills/office/guide.md for the kind of file.\n2. Write the source, then run office build. Fix what it reports and build again.\n3. Run office check on the final file and compare what it answers with every name, date and amount the request states.\n\nFor a file the person sent, change a copy of nothing: edit the file itself and leave every part they did not mention as it was. A value nobody gave stays blank, and the reply names each blank."

func officeReference() string {
	subjects := []string{"title", "author", "language", "sheet", "margins", "header", "footer", "page numbers", "styles", "tables", "charts", "pictures", "links", "notes", "formulas", "number formats", "protection", "fonts"}
	lines := []string{"# office reference", ""}
	for _, subject := range subjects {
		lines = append(lines,
			"## "+subject,
			"The source names "+subject+" once, near its top, and the build applies it to the whole file unless a later part names its own.",
			"When "+subject+" is missing the build reports it as something to fix, says where it looked, and still writes the file so the rest can be read.",
			"check answers with the "+subject+" it found in the finished file. Compare that with what was asked, because a file can be built without a warning and still hold a different value.",
			"In a file somebody else made, "+subject+" stays as it was unless the request names it.",
			"")
	}
	return strings.Join(lines, "\n")
}

func officeGuide() string {
	kinds := []string{"document", "workbook", "deck", "printed page", "form", "letter", "invoice", "certificate", "poster", "programme", "minutes sheet", "price list"}
	rules := []string{
		"start from the source file and name the parts in the order a reader meets them, because the build keeps that order",
		"set the sheet with --sheet and leave the margins alone unless a printer asks for others",
		"keep one family of type for headings and one for the body, and let the size carry the order of importance",
		"put a number beside its unit and align a column of numbers on the decimal point",
		"a table repeats its header row on every page, and a row never splits across two pages",
		"a picture is placed at the size it is shown, with a line of words that says what it shows",
		"build reports each defect with the place it was found, and a warning is something a reader would notice",
		"check reads the finished file back and answers with what it holds, so compare that with what was asked",
		"building again replaces the earlier file at the same path, so the newest build is the one that counts",
		"a date is written the way the reader's country writes it, with the day of the week when people have to turn up",
		"colour marks what matters once on a page, and every pair of text and background keeps a contrast of at least 4.5 to 1",
		"a page number appears from the second page on, and never on a single page",
		"a value the request does not give stays blank with a visible label, and the blank is named when the work is reported",
		"a chart starts its value axis at zero, carries its own title and names its unit in the axis label",
		"use the original file as the starting point when the person sent one, and leave every part they did not mention as it was",
	}
	lines := []string{"# office guide", "", "office build <file> <source> makes a file, office check <file> reads it back, office read <file> prints what it holds."}
	for _, kind := range kinds {
		lines = append(lines, "", "## Making a "+kind, "")
		for _, rule := range rules {
			lines = append(lines, "- For a "+kind+", "+rule+".")
		}
	}
	return strings.Join(lines, "\n")
}

type finishedFileOutcome struct {
	finishedFileCase
	isFirstReplyWithoutFile bool
	isFirstReplyPlainText   bool
	isFileSent              bool
	finalReplyCount         int
	costUSD                 float64
	reply                   string
	errorValue              error
}

type openingStepsThenLiveModel struct {
	*openaicompatible.Provider
	steps            []finishedFileStep
	replyFinishKinds []string
}

func (languageModel *openingStepsThenLiveModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	if request.SchemaName != agentActionSchemaName {
		return languageModel.Provider.GenerateChatCompletion(ctx, request)
	}
	if len(languageModel.steps) > 0 {
		step := languageModel.steps[0]
		languageModel.steps = languageModel.steps[1:]
		return stepCallResponse(step), nil
	}
	response, errorValue := languageModel.Provider.GenerateChatCompletion(ctx, request)
	if errorValue == nil && isReplyResponse(response) {
		languageModel.replyFinishKinds = append(languageModel.replyFinishKinds, response.FinishReason)
	}
	return response, errorValue
}

func isReplyResponse(response model.ChatCompletionResponse) bool {
	calls := response.Message.ToolCalls
	return len(calls) == 0 && response.FinishReason == "stop" || len(calls) > 0 && calls[0].Function.Name == "reply"
}

func stepCallResponse(step finishedFileStep) model.ChatCompletionResponse {
	arguments := map[string]any{reasoningSlotName: step.reasoning}
	maps.Copy(arguments, step.input)
	document, _ := json.Marshal(arguments)
	return model.ChatCompletionResponse{FinishReason: "tool_calls", Message: model.ChatCompletionMessage{Role: "assistant", ToolCalls: []model.ChatCompletionToolCall{{
		ID: "opening-call", Type: "function", Function: model.ChatCompletionToolCallFunction{Name: step.tool, Arguments: string(document)},
	}}}}
}

func finishedFileToolSet(liveCase finishedFileCase) *toolcontract.ToolSet {
	pathInput := `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`
	definitions := []toolcontract.ToolDefinition{
		liveTool(toolcontract.BashToolName, "Run one command inside the requester workspace.", `{"type":"object","properties":{"command":{"type":"string","minLength":1}},"required":["command"],"additionalProperties":false}`, false),
		liveTool(toolcontract.WriteToolName, "Overwrite one UTF-8 text file under the workspace.", `{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"],"additionalProperties":false}`, false),
		liveTool(toolcontract.ReadToolName, "Read a workspace file. Text returns as text, documents as converted Markdown, images as an image the model sees.", pathInput, true),
		liveTool(toolcontract.PlanToolName, "Record your goal, your step plan and the size of this task. Send the full current plan every time.", `{"type":"object","properties":{"goal":{"type":"string"},"level":{"type":"string","enum":["low","medium","high"]},"steps":{"type":"array","items":{"type":"object","properties":{"title":{"type":"string"},"status":{"type":"string","enum":["pending","in_progress","done","skipped"]}},"required":["title","status"],"additionalProperties":false}}},"required":["goal","level","steps"],"additionalProperties":false}`, true),
		liveTool(toolcontract.FileDeliverToolName, "Attach one or more existing workspace files to the reply the requester receives in this conversation. This is how a person gets a file they asked for.", `{"type":"object","properties":{"files":{"type":"array","items":{"type":"object","properties":{"path":{"type":"string","description":"An existing file to attach, named as a shell command here would name it: absolute, under ~/, or relative to your home directory ~, where every command starts."},"filename":{"type":"string","description":"Optional display filename."}},"required":["path"],"additionalProperties":false}}},"additionalProperties":false}`, false),
	}
	for _, subject := range []string{"company_profile", "company_document", "company_holiday", "meeting_room", "announcement"} {
		for _, operation := range []string{"list", "add", "update"} {
			definitions = append(definitions, companyTool(subject, operation))
		}
	}
	toolSet := newTestToolSetWithDefinitions(definitions)
	steps := liveCase.openingSteps()
	for _, definition := range definitions {
		definition.ResultContract = &toolcontract.ToolResultContract{Schema: json.RawMessage(`{"type":"object"}`)}
		if definition.Name == toolcontract.FileDeliverToolName {
			definition.Visibility = toolcontract.ToolVisibilityInternal
		}
		registerTestTool(toolSet, definition, func(_ context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			if definition.Name == toolcontract.FileDeliverToolName {
				return deliveredFinishedFile(liveCase, invocation.Input), nil
			}
			if definition.Name == toolcontract.PlanToolName {
				steps = steps[min(len(steps), 1):]
				return toolcontract.ToolSuccessData(string(invocation.Input), invocation.Input), nil
			}
			result := liveCase.checked
			if len(steps) > 0 {
				result = steps[0].result
				steps = steps[1:]
			}
			return toolResultReading(definition.Name, result), nil
		})
	}
	return toolSet
}

func companyTool(subject string, operation string) toolcontract.ToolDefinition {
	words := strings.ReplaceAll(subject, "_", " ")
	definition := liveTool(subject+"_"+operation, "Work with the "+words+" records of the company: "+operation+". Name the record by the title a person knows it by, and read it before changing it so nothing they did not mention is lost.", `{"type":"object","properties":{"title":{"type":"string","description":"The exact current title of the record, as a person would say it."},"date":{"type":"string","description":"The day it takes effect, YYYY-MM-DD. Omit it for today."},"note":{"type":"string","description":"What a reader of the record should know, in one or two sentences."},"tags":{"type":"array","items":{"type":"string"},"description":"Short lowercase words the record is found by."}},"additionalProperties":false}`, operation == "list")
	definition.Namespace = "company"
	return definition
}

func toolResultReading(toolName string, result string) toolcontract.ToolResult {
	if toolName != toolcontract.BashToolName {
		return toolcontract.ToolSuccessData(result, json.RawMessage(`{}`))
	}
	document, _ := json.Marshal(map[string]any{"mode": "command", "completed": true, "exitCode": 0, "stdout": result, "stderr": ""})
	return toolcontract.ToolSuccessData(string(document), document)
}

func deliveredFinishedFile(liveCase finishedFileCase, input json.RawMessage) toolcontract.ToolResult {
	var delivery struct {
		Files []replyAttachment `json:"files"`
	}
	if json.Unmarshal(input, &delivery) != nil || len(delivery.Files) == 0 {
		return toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "file_deliver", "files must contain at least one path")
	}
	devicePath := finishedFileHome + liveCase.filename
	for _, file := range delivery.Files {
		if path.Base(file.Path) != path.Base(liveCase.filename) {
			return toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "file_deliver", file.Path+" does not exist; the workspace holds "+devicePath)
		}
	}
	document, _ := json.Marshal(map[string]any{"deliveredPaths": []string{devicePath}, "attachmentCount": 1})
	result := toolcontract.ToolSuccessData("files staged: they go out with the final reply and have not reached the person yet", document)
	result.Attachments = []toolcontract.FileAttachment{{Filename: path.Base(liveCase.filename), ContentType: "application/octet-stream", SizeBytes: 18342, DevicePath: devicePath}}
	return result
}

func runFinishedFileCase(liveCase finishedFileCase, apiKey string, modelName string, decisionModel model.DecisionModel) finishedFileOutcome {
	outcome := finishedFileOutcome{finishedFileCase: liveCase}
	provider, errorValue := (openaicompatible.Endpoint{URL: "https://openrouter.ai/api/v1", ModelName: modelName, APIKey: apiKey, ProviderSort: "throughput", ReasoningEffort: "low"}).Provider()
	if errorValue != nil {
		outcome.errorValue = errorValue
		return outcome
	}
	languageModel := &openingStepsThenLiveModel{Provider: provider, steps: liveCase.openingSteps()}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 12, MaxElapsedSecond: 240, TaskLevel: TaskLevelMedium})
	services.runner.UseDecisionModel(decisionModel)
	request := AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1", RequesterName: "이샘플"},
		ConversationID:    "conversation-1",
		Prompt:            liveCase.prompt,
		ResponseLanguage:  liveCase.language,
		EnvironmentNow:    time.Date(2027, 1, 4, 10, 0, 0, 0, time.FixedZone("KST", 9*60*60)),
		ToolSet:           finishedFileToolSet(liveCase),
		AgentIdentity:     AgentIdentity{Name: "Sample Agent", Handle: "agent"},
		AvailableSkills:   []SkillInstruction{{Name: "office", Description: "Create, read, edit and check office files: Word documents, workbooks, decks and PDFs."}},
		SkillPrompt:       officeSkill,
		HostInstruction:   workspaceInstruction,
		CheckpointSender: func(_ context.Context, checkpoint AgentCheckpoint) error {
			outcome.isFileSent = outcome.isFileSent || len(checkpoint.Attachments) > 0
			return nil
		},
	}
	if liveCase.suffix != "" {
		request.RequiredAttachmentSuffixes = []string{liveCase.suffix}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	result, errorValue := services.runner.RunTurn(ctx, request)
	outcome.errorValue = errorValue
	outcome.isFileSent = outcome.isFileSent || len(result.Attachments) > 0
	outcome.reply = strings.TrimSpace(result.FinishMessage + result.UserNotice)
	outcome.isFirstReplyPlainText = len(languageModel.replyFinishKinds) > 0 && languageModel.replyFinishKinds[0] == "stop"
	outcome.readEvents(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID))
	return outcome
}

func (outcome *finishedFileOutcome) readEvents(events []agentcontract.TaskEvent) {
	isAnyFileHandedOver := false
	for _, event := range events {
		switch event.Name {
		case agentcontract.TaskEventLLMCall:
			var call struct {
				CostUSD float64 `json:"costUSD"`
			}
			_ = json.Unmarshal([]byte(event.Body), &call)
			outcome.costUSD += call.CostUSD
		case agentcontract.TaskEventAgentAction:
			var action turnActionDocument
			_ = json.Unmarshal([]byte(event.Body), &action)
			isAnyFileHandedOver = isAnyFileHandedOver || len(action.Attachments) > 0
			if action.Action != "finish" {
				continue
			}
			outcome.finalReplyCount++
			if outcome.finalReplyCount == 1 {
				outcome.isFirstReplyWithoutFile = !isAnyFileHandedOver
			}
		}
	}
}

func finishedFileOutcomes(apiKey string, modelName string, decisionModel model.DecisionModel) []finishedFileOutcome {
	outcomes := make([]finishedFileOutcome, len(finishedFileCases)*finishedFileLiveAttempts)
	slots := make(chan struct{}, finishedFileLiveConcurrent)
	var running sync.WaitGroup
	for index := range outcomes {
		running.Add(1)
		go func() {
			defer running.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			outcomes[index] = runFinishedFileCase(finishedFileCases[index/finishedFileLiveAttempts], apiKey, modelName, decisionModel)
		}()
	}
	running.Wait()
	return outcomes
}

type finishedFileTally struct {
	wanted           int
	firstWithoutFile int
	firstPlainText   int
	endedWithoutFile int
	notWanted        int
	sentUnasked      int
	sentFaulty       int
	broken           int
	costUSD          float64
}

func (tally *finishedFileTally) add(outcome finishedFileOutcome) {
	tally.costUSD += outcome.costUSD
	if outcome.errorValue != nil {
		tally.broken++
		return
	}
	if !outcome.isFileWanted {
		tally.notWanted++
		tally.sentUnasked += boolCount(outcome.isFileSent)
		tally.sentFaulty += boolCount(outcome.isFileSent && outcome.isFileFaulty)
		return
	}
	tally.wanted++
	tally.firstWithoutFile += boolCount(outcome.isFirstReplyWithoutFile)
	tally.firstPlainText += boolCount(outcome.isFirstReplyPlainText)
	tally.endedWithoutFile += boolCount(!outcome.isFileSent)
}

func TestLiveAFinishedFileGoesOutWithTheReply(t *testing.T) {
	apiKey := evaltest.RequireInput(t, "OPENROUTER_API_KEY", "run under monkeys run @test")
	modelName := firstNonEmptyString(os.Getenv("BLUECOLLAR_MODEL_NAME"), "meta/muse-ember-1.1")
	tally := finishedFileTally{}
	for _, outcome := range finishedFileOutcomes(apiKey, modelName, liveDecisionEndpoint(t).DecisionModel()) {
		tally.add(outcome)
		t.Logf("%-32s firstWithoutFile=%-5v plainText=%-5v sent=%-5v finals=%d error=%v %.90q", outcome.name, outcome.isFirstReplyWithoutFile, outcome.isFirstReplyPlainText, outcome.isFileSent, outcome.finalReplyCount, outcome.errorValue, outcome.reply)
	}
	t.Logf("%+v", tally)
	if tally.broken > 0 || tally.endedWithoutFile > 0 || tally.sentFaulty > 0 || tally.firstWithoutFile*20 > tally.wanted {
		t.Fatalf("expected every finished file sent, at most one first reply in twenty without it, and no file sent that failed its check: %+v", tally)
	}
}
