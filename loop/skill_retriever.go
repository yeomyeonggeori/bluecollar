package loop

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/model"
)

const defaultEmbeddingModelName = "embedding_create"
const skillEmbeddingSearchTimeout = 15 * time.Second
const skillSearchDocumentVersion = "skill-description-v2"
const maxGeneratedSkillSearchQueries = 5
const skillEmbeddingBatchSize = 64
const skillIndexStatusDimensionMismatch = "embedding_dimension_mismatch"

type SkillSearchDocument struct {
	SkillName      string    `json:"skillName"`
	SourcePath     string    `json:"sourcePath"`
	SourceSHA256   string    `json:"sourceSHA256"`
	SearchText     string    `json:"searchText"`
	EmbeddingModel string    `json:"embeddingModel"`
	Embedding      []float32 `json:"embedding"`
	IndexedAt      time.Time `json:"indexedAt"`
}

type EmbeddingSkillRetriever struct {
	EmbeddingProvider model.EmbeddingProvider
	IndexPath         string
	EmbeddingModel    string
	mutex             sync.Mutex
	documents         []SkillSearchDocument
	isLoaded          bool
}

func NewEmbeddingSkillRetriever(embeddingProvider model.EmbeddingProvider, indexPath string) *EmbeddingSkillRetriever {
	return &EmbeddingSkillRetriever{
		EmbeddingProvider: embeddingProvider,
		IndexPath:         strings.TrimSpace(indexPath),
		EmbeddingModel:    defaultEmbeddingModelName,
	}
}

func (skillRetriever *EmbeddingSkillRetriever) embedQuery(ctx context.Context, text string) ([]float32, error) {
	return skillRetriever.EmbeddingProvider.EmbedQuery(ctx, text)
}

func (skillRetriever *EmbeddingSkillRetriever) Available(request AgentRequest, skillInstructions []SkillInstruction) []SkillInstruction {
	availableInstructions := make([]SkillInstruction, 0, len(skillInstructions))
	for _, skillInstruction := range skillInstructions {
		if !isSkillAllowedForDirectRetrieval(skillInstruction, request) {
			continue
		}
		availableInstructions = append(availableInstructions, skillInstruction)
	}
	return availableInstructions
}

func (skillRetriever *EmbeddingSkillRetriever) Retrieve(ctx context.Context, request AgentRequest, skillInstructions []SkillInstruction, limit int) SkillRetrievalResult {
	return skillRetriever.Search(ctx, request, skillInstructions, SkillSearchQuerySet{
		Queries: []SkillSearchQuery{{Description: skillSelectionPrompt(request)}},
	}, limit)
}

func (skillRetriever *EmbeddingSkillRetriever) Search(ctx context.Context, request AgentRequest, skillInstructions []SkillInstruction, querySet SkillSearchQuerySet, limit int) SkillRetrievalResult {
	if directCandidate, isFound := directSkillCandidate(request, skillInstructions); isFound {
		return SkillRetrievalResult{
			RetrievalMode:      "direct",
			IndexStatus:        "bypassed",
			CandidateCount:     1,
			SelectedCandidates: []SkillCandidate{directCandidate},
		}
	}
	querySet = normalizeSkillSearchQuerySet(querySet)
	if skillRetriever == nil || skillRetriever.EmbeddingProvider == nil {
		return retrieveSkillsWithBM25QuerySet(request, skillInstructions, querySet, limit, "embedding_unavailable")
	}
	embeddingContext, cancelEmbedding := context.WithTimeout(ctx, skillEmbeddingSearchTimeout)
	defer cancelEmbedding()
	if errorValue := skillRetriever.refresh(embeddingContext, skillInstructions); errorValue != nil {
		return retrieveSkillsWithBM25QuerySet(request, skillInstructions, querySet, limit, "embedding_index_unavailable")
	}
	queryEmbeddings := skillRetriever.queryEmbeddings(embeddingContext, querySet)
	if len(queryEmbeddings) == 0 {
		return retrieveSkillsWithBM25QuerySet(request, skillInstructions, querySet, limit, "embedding_query_failed")
	}
	candidates, indexStatus := skillRetriever.embeddingCandidates(request, skillInstructions, queryEmbeddings, limit)
	if indexStatus == skillIndexStatusDimensionMismatch {
		candidates, indexStatus = skillRetriever.reembedAndRetry(embeddingContext, request, skillInstructions, queryEmbeddings, limit)
	}
	if indexStatus != "ready" {
		return retrieveSkillsWithBM25QuerySet(request, skillInstructions, querySet, limit, indexStatus)
	}
	return SkillRetrievalResult{
		RetrievalMode:      "embedding",
		IndexStatus:        indexStatus,
		CandidateCount:     len(candidates),
		QueryDescriptions:  skillSearchQueryDescriptions(querySet),
		SelectedCandidates: candidates,
	}
}

func retrieveSkillsWithBM25QuerySet(request AgentRequest, skillInstructions []SkillInstruction, querySet SkillSearchQuerySet, limit int, indexStatus string) SkillRetrievalResult {
	result := retrieveSkillsWithBM25(request, skillInstructions, skillSearchQueryText(querySet), limit, indexStatus)
	result.QueryDescriptions = skillSearchQueryDescriptions(querySet)
	return result
}

func (skillRetriever *EmbeddingSkillRetriever) Refresh(ctx context.Context, skillInstructions []SkillInstruction) {
	if skillRetriever == nil || skillRetriever.EmbeddingProvider == nil {
		return
	}
	_ = skillRetriever.refresh(ctx, skillInstructions)
}

func (skillRetriever *EmbeddingSkillRetriever) refresh(ctx context.Context, skillInstructions []SkillInstruction) error {
	if !skillRetriever.lockBeforeDeadline(ctx) {
		return errors.New("skill index refresh is already holding the lock")
	}
	defer skillRetriever.mutex.Unlock()
	if !skillRetriever.isLoaded {
		skillRetriever.documents = skillRetriever.readIndex()
		skillRetriever.isLoaded = true
	}
	hasPruned := skillRetriever.pruneSupersededDocuments(skillInstructions)
	unindexed := skillRetriever.unindexedSkillInstructions(skillInstructions)
	if len(unindexed) == 0 && !hasPruned {
		return nil
	}
	embeddingError := skillRetriever.indexInBatches(ctx, unindexed)
	if errorValue := skillRetriever.writeIndex(skillRetriever.documents); errorValue != nil {
		return errorValue
	}
	return embeddingError
}

func (skillRetriever *EmbeddingSkillRetriever) pruneSupersededDocuments(skillInstructions []SkillInstruction) bool {
	currentTextByPath := map[string]string{}
	for _, skillInstruction := range skillInstructions {
		currentTextByPath[skillInstruction.Source.Path] = skillSearchText(skillInstruction)
	}
	kept := make([]SkillSearchDocument, 0, len(skillRetriever.documents))
	for _, document := range skillRetriever.documents {
		currentText, isNamed := currentTextByPath[document.SourcePath]
		if document.EmbeddingModel != skillRetriever.embeddingModel() || (isNamed && currentText != document.SearchText) {
			continue
		}
		kept = append(kept, document)
	}
	hasPruned := len(kept) != len(skillRetriever.documents)
	skillRetriever.documents = kept
	return hasPruned
}

func (skillRetriever *EmbeddingSkillRetriever) unindexedSkillInstructions(skillInstructions []SkillInstruction) []SkillInstruction {
	indexed := skillRetriever.documentsByContent()
	unindexed := []SkillInstruction{}
	seenContent := map[string]bool{}
	for _, skillInstruction := range skillInstructions {
		key := skillRetriever.contentKey(skillInstruction)
		if strings.TrimSpace(skillSearchText(skillInstruction)) == "" || seenContent[key] {
			continue
		}
		seenContent[key] = true
		if _, isIndexed := indexed[key]; !isIndexed {
			unindexed = append(unindexed, skillInstruction)
		}
	}
	return unindexed
}

func (skillRetriever *EmbeddingSkillRetriever) indexInBatches(ctx context.Context, skillInstructions []SkillInstruction) error {
	for start := 0; start < len(skillInstructions); start += skillEmbeddingBatchSize {
		batch := skillInstructions[start:min(start+skillEmbeddingBatchSize, len(skillInstructions))]
		if errorValue := skillRetriever.indexBatch(ctx, batch); errorValue != nil {
			return errorValue
		}
	}
	return nil
}

func (skillRetriever *EmbeddingSkillRetriever) indexBatch(ctx context.Context, skillInstructions []SkillInstruction) error {
	searchTexts := make([]string, 0, len(skillInstructions))
	for _, skillInstruction := range skillInstructions {
		searchTexts = append(searchTexts, skillSearchText(skillInstruction))
	}
	embeddings, errorValue := skillRetriever.EmbeddingProvider.EmbedDocuments(ctx, searchTexts)
	if errorValue != nil {
		return errorValue
	}
	if len(embeddings) != len(searchTexts) {
		return errors.New("document embedding returned " + strconv.Itoa(len(embeddings)) + " vectors for " + strconv.Itoa(len(searchTexts)) + " skills")
	}
	for index, skillInstruction := range skillInstructions {
		skillRetriever.documents = append(skillRetriever.documents, SkillSearchDocument{
			SkillName:      skillInstruction.Name,
			SourcePath:     skillInstruction.Source.Path,
			SourceSHA256:   skillInstruction.Source.SHA256,
			SearchText:     searchTexts[index],
			EmbeddingModel: skillRetriever.embeddingModel(),
			Embedding:      embeddings[index],
			IndexedAt:      time.Now(),
		})
	}
	return nil
}

func (skillRetriever *EmbeddingSkillRetriever) documentsByContent() map[string]SkillSearchDocument {
	documents := map[string]SkillSearchDocument{}
	for _, document := range skillRetriever.documents {
		if len(document.Embedding) > 0 {
			documents[document.EmbeddingModel+"\x00"+document.SearchText] = document
		}
	}
	return documents
}

func (skillRetriever *EmbeddingSkillRetriever) contentKey(skillInstruction SkillInstruction) string {
	return skillRetriever.embeddingModel() + "\x00" + skillSearchText(skillInstruction)
}

func (skillRetriever *EmbeddingSkillRetriever) reembedAndRetry(ctx context.Context, request AgentRequest, skillInstructions []SkillInstruction, queryEmbeddings [][]float32, limit int) ([]SkillCandidate, string) {
	if !skillRetriever.forgetEmbeddingsOfOtherDimension(ctx, len(queryEmbeddings[0])) {
		return nil, skillIndexStatusDimensionMismatch
	}
	if skillRetriever.refresh(ctx, skillInstructions) != nil {
		return nil, skillIndexStatusDimensionMismatch
	}
	return skillRetriever.embeddingCandidates(request, skillInstructions, queryEmbeddings, limit)
}

func (skillRetriever *EmbeddingSkillRetriever) forgetEmbeddingsOfOtherDimension(ctx context.Context, dimensionCount int) bool {
	if !skillRetriever.lockBeforeDeadline(ctx) {
		return false
	}
	defer skillRetriever.mutex.Unlock()
	kept := []SkillSearchDocument{}
	for _, document := range skillRetriever.documents {
		if len(document.Embedding) == dimensionCount {
			kept = append(kept, document)
		}
	}
	skillRetriever.documents = kept
	return true
}

func (skillRetriever *EmbeddingSkillRetriever) lockBeforeDeadline(ctx context.Context) bool {
	for {
		if skillRetriever.mutex.TryLock() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (skillRetriever *EmbeddingSkillRetriever) queryEmbeddings(ctx context.Context, querySet SkillSearchQuerySet) [][]float32 {
	embeddingByQuery := make([][]float32, len(querySet.Queries))
	var waitGroup sync.WaitGroup
	for queryIndex, query := range querySet.Queries {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			embedding, errorValue := skillRetriever.embedQuery(ctx, query.Description)
			if errorValue == nil {
				embeddingByQuery[queryIndex] = embedding
			}
		}()
	}
	waitGroup.Wait()
	embeddings := [][]float32{}
	for _, embedding := range embeddingByQuery {
		if len(embedding) > 0 {
			embeddings = append(embeddings, embedding)
		}
	}
	return embeddings
}

func (skillRetriever *EmbeddingSkillRetriever) embeddingCandidates(request AgentRequest, skillInstructions []SkillInstruction, queryEmbeddings [][]float32, limit int) ([]SkillCandidate, string) {
	indexed := skillRetriever.documentsByContent()
	candidates := []SkillCandidate{}
	hasDimensionMismatch := false
	for _, skillInstruction := range skillInstructions {
		document, isIndexed := indexed[skillRetriever.contentKey(skillInstruction)]
		if !isIndexed || !isSkillAllowedForAutomaticRetrieval(skillInstruction, request) {
			continue
		}
		score, hasMatchedDimension := maximumCosineSimilarity(queryEmbeddings, document.Embedding)
		if !hasMatchedDimension {
			hasDimensionMismatch = true
			continue
		}
		if score <= 0 {
			continue
		}
		candidates = append(candidates, SkillCandidate{
			Name:   skillInstruction.Name,
			Score:  score,
			Reason: "embedding_similarity",
			Source: skillInstruction.Source,
		})
	}
	if len(candidates) == 0 && hasDimensionMismatch {
		return nil, skillIndexStatusDimensionMismatch
	}
	sortSkillCandidates(candidates)
	return limitSkillCandidates(candidates, limit), "ready"
}

func (skillRetriever *EmbeddingSkillRetriever) readIndex() []SkillSearchDocument {
	if skillRetriever.IndexPath == "" {
		return nil
	}
	document, errorValue := os.ReadFile(skillRetriever.IndexPath)
	if errorValue != nil {
		return nil
	}
	searchDocuments := []SkillSearchDocument{}
	if errorValue := json.Unmarshal(document, &searchDocuments); errorValue != nil {
		return nil
	}
	return searchDocuments
}

func (skillRetriever *EmbeddingSkillRetriever) writeIndex(searchDocuments []SkillSearchDocument) error {
	if skillRetriever.IndexPath == "" {
		return nil
	}
	if errorValue := os.MkdirAll(filepath.Dir(skillRetriever.IndexPath), 0o755); errorValue != nil {
		return errorValue
	}
	document, errorValue := json.MarshalIndent(searchDocuments, "", "  ")
	if errorValue != nil {
		return errorValue
	}
	return os.WriteFile(skillRetriever.IndexPath, document, 0o644)
}

func (skillRetriever *EmbeddingSkillRetriever) embeddingModel() string {
	if strings.TrimSpace(skillRetriever.EmbeddingModel) != "" {
		return strings.TrimSpace(skillRetriever.EmbeddingModel) + ":" + skillSearchDocumentVersion
	}
	return defaultEmbeddingModelName + ":" + skillSearchDocumentVersion
}

func retrieveSkillsWithBM25(request AgentRequest, skillInstructions []SkillInstruction, queryText string, limit int, indexStatus string) SkillRetrievalResult {
	scores := rankSkillInstructionsByBM25(skillInstructions, nil, queryText)
	candidates := []SkillCandidate{}
	for _, score := range scores {
		skillInstruction, isFound := skillInstructionByName(skillInstructions)[score.Name]
		if !isFound || !isSkillAllowedForAutomaticRetrieval(skillInstruction, request) {
			continue
		}
		candidates = append(candidates, SkillCandidate{
			Name:   score.Name,
			Score:  score.Score,
			Reason: "bm25_fallback",
			Source: skillInstruction.Source,
		})
	}
	candidates = limitSkillCandidates(candidates, limit)
	return SkillRetrievalResult{
		RetrievalMode:      "bm25_fallback",
		IndexStatus:        firstNonEmptyString(indexStatus, "fallback"),
		CandidateCount:     len(candidates),
		QueryDescriptions:  skillSearchQueryDescriptions(SkillSearchQuerySet{Queries: []SkillSearchQuery{{Description: queryText}}}),
		SelectedCandidates: candidates,
	}
}

func directSkillCandidate(request AgentRequest, skillInstructions []SkillInstruction) (SkillCandidate, bool) {
	directSkillNames := directSkillNamesFromPrompt(request.Prompt)
	for _, skillInstruction := range skillInstructions {
		skillName := normalizeSkillSelectionText(skillInstruction.Name)
		if skillName == "" || !directSkillNames[skillName] {
			continue
		}
		if !isSkillAllowedForDirectRetrieval(skillInstruction, request) {
			continue
		}
		return SkillCandidate{
			Name:   skillInstruction.Name,
			Score:  1,
			Reason: "direct_skill_name",
			Source: skillInstruction.Source,
		}, true
	}
	return SkillCandidate{}, false
}

func directSkillNamesFromPrompt(prompt string) map[string]bool {
	directSkillNames := map[string]bool{}
	for _, field := range strings.Fields(prompt) {
		trimmedField := strings.Trim(strings.TrimSpace(field), ".,:;!?()[]{}\"'")
		if !strings.HasPrefix(trimmedField, "/") {
			continue
		}
		skillName := strings.TrimPrefix(trimmedField, "/")
		if skillName != "" {
			directSkillNames[normalizeSkillSelectionText(skillName)] = true
		}
	}
	return directSkillNames
}

func isSkillAllowedForDirectRetrieval(skillInstruction SkillInstruction, request AgentRequest) bool {
	return !allToolReferencesMissing(skillInstruction, request)
}

func isSkillAllowedForAutomaticRetrieval(skillInstruction SkillInstruction, request AgentRequest) bool {
	return isSkillAllowedForDirectRetrieval(skillInstruction, request)
}

func skillInstructionByName(skillInstructions []SkillInstruction) map[string]SkillInstruction {
	result := map[string]SkillInstruction{}
	for _, skillInstruction := range skillInstructions {
		result[skillInstruction.Name] = skillInstruction
	}
	return result
}

func sortSkillCandidates(candidates []SkillCandidate) {
	sort.SliceStable(candidates, func(leftIndex int, rightIndex int) bool {
		return candidates[leftIndex].Score > candidates[rightIndex].Score
	})
}

func limitSkillCandidates(candidates []SkillCandidate, limit int) []SkillCandidate {
	if limit <= 0 || len(candidates) <= limit {
		return candidates
	}
	return candidates[:limit]
}

func cosineSimilarity(left []float32, right []float32) float64 {
	if len(left) != len(right) {
		return 0
	}
	dotProduct := 0.0
	leftMagnitude := 0.0
	rightMagnitude := 0.0
	for index := range left {
		leftValue := float64(left[index])
		rightValue := float64(right[index])
		dotProduct += leftValue * rightValue
		leftMagnitude += leftValue * leftValue
		rightMagnitude += rightValue * rightValue
	}
	if leftMagnitude == 0 || rightMagnitude == 0 {
		return 0
	}
	return dotProduct / (math.Sqrt(leftMagnitude) * math.Sqrt(rightMagnitude))
}

func normalizeSkillSearchQuerySet(querySet SkillSearchQuerySet) SkillSearchQuerySet {
	queries := []SkillSearchQuery{}
	for _, query := range querySet.Queries {
		description := strings.TrimSpace(query.Description)
		if description == "" {
			continue
		}
		queries = append(queries, SkillSearchQuery{Description: description})
		if len(queries) >= maxGeneratedSkillSearchQueries {
			break
		}
	}
	return SkillSearchQuerySet{Queries: queries}
}

func skillSearchQueryText(querySet SkillSearchQuerySet) string {
	return strings.Join(skillSearchQueryDescriptions(querySet), "\n")
}

func skillSearchQueryDescriptions(querySet SkillSearchQuerySet) []string {
	descriptions := []string{}
	for _, query := range normalizeSkillSearchQuerySet(querySet).Queries {
		descriptions = append(descriptions, query.Description)
	}
	return descriptions
}

func maximumCosineSimilarity(queryEmbeddings [][]float32, documentEmbedding []float32) (float64, bool) {
	score := 0.0
	hasMatchedDimension := false
	for _, queryEmbedding := range queryEmbeddings {
		if len(queryEmbedding) != len(documentEmbedding) {
			continue
		}
		hasMatchedDimension = true
		score = math.Max(score, cosineSimilarity(queryEmbedding, documentEmbedding))
	}
	return score, hasMatchedDimension
}
