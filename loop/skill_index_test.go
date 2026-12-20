package loop

import (
	"context"
	"path/filepath"
	"testing"
)

type countingDocumentEmbedder struct {
	constantEmbeddingProvider
	documentCalls [][]string
}

func (embedder *countingDocumentEmbedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	embedder.documentCalls = append(embedder.documentCalls, append([]string{}, texts...))
	return embedder.constantEmbeddingProvider.EmbedDocuments(ctx, texts)
}

func indexedSkill(name string, description string, sourceSHA256 string) SkillInstruction {
	return SkillInstruction{Name: name, Description: description, Source: InstructionSource{Path: "skills/" + name + "/SKILL.md", SHA256: sourceSHA256, SkillName: name}}
}

func TestASkillIsEmbeddedOnceForWhatItSaysWhoeverAsksAndWhateverItsFileIs(t *testing.T) {
	embedder := &countingDocumentEmbedder{}
	indexPath := filepath.Join(t.TempDir(), "skill-index.json")
	calendar, weather := indexedSkill("calendar", "Read or write the calendar.", "sha-1"), indexedSkill("weather", "Look up the weather.", "sha-1")

	if errorValue := NewEmbeddingSkillRetriever(embedder, indexPath).refresh(context.Background(), []SkillInstruction{calendar, weather}); errorValue != nil {
		t.Fatal(errorValue)
	}
	restarted := NewEmbeddingSkillRetriever(embedder, indexPath)
	for _, skillInstructions := range [][]SkillInstruction{
		{calendar},
		{indexedSkill("calendar", "Read or write the calendar.", "sha-2"), weather},
		{calendar, weather},
	} {
		if errorValue := restarted.refresh(context.Background(), skillInstructions); errorValue != nil {
			t.Fatal(errorValue)
		}
	}

	if len(embedder.documentCalls) != 1 || len(embedder.documentCalls[0]) != 2 {
		t.Fatalf("an embedding is a function of the text it embeds; a call naming fewer skills, a restart or a rewritten file is no reason to embed the same text again, got calls %v", embedder.documentCalls)
	}
}

func TestOnlyTheSkillsWhoseWordsChangedAreEmbeddedAndInOneCall(t *testing.T) {
	embedder := &countingDocumentEmbedder{}
	retriever := NewEmbeddingSkillRetriever(embedder, filepath.Join(t.TempDir(), "skill-index.json"))
	kept := indexedSkill("calendar", "Read or write the calendar.", "sha-1")
	if errorValue := retriever.refresh(context.Background(), []SkillInstruction{kept, indexedSkill("weather", "Look up the weather.", "sha-1")}); errorValue != nil {
		t.Fatal(errorValue)
	}

	changed := []SkillInstruction{kept, indexedSkill("weather", "Look up the weather and the forecast.", "sha-2"), indexedSkill("mail", "Read and send mail.", "sha-1")}
	if errorValue := retriever.refresh(context.Background(), changed); errorValue != nil {
		t.Fatal(errorValue)
	}

	if len(embedder.documentCalls) != 2 || len(embedder.documentCalls[1]) != 2 {
		t.Fatalf("expected the changed and the new skill embedded together in one call, got %v", embedder.documentCalls)
	}
}
