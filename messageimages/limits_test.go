package messageimages

import (
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestAnImageLeftOutKeepsItsFileFacts(t *testing.T) {
	parts := []agentcontract.AgentPart{}
	for range MostFromThePerson + 1 {
		parts = append(parts, agentcontract.AgentPart{
			Type:  agentcontract.AgentPartTypeImage,
			Image: &agentcontract.AgentImagePart{MimeType: "image/png", DataBase64: "aGVsbG8="},
			File:  &agentcontract.AgentFilePart{Path: "/photo.png"},
		})
	}

	kept := WithFirstImages(parts, MostFromThePerson)

	if len(kept) != len(parts) || len(ImagePartsOf(kept)) != MostFromThePerson {
		t.Fatalf("expected every part and %d images, got %d and %d", MostFromThePerson, len(kept), len(ImagePartsOf(kept)))
	}
	if last := kept[len(kept)-1]; last.Type != agentcontract.AgentPartTypeFile || last.File.Path != "/photo.png" {
		t.Fatalf("the file can no longer be found: %+v", last)
	}
	if count := len(ImageMessageParts(parts)); count != MostFromThePerson {
		t.Fatalf("intake sends %d images in one request", count)
	}
}
