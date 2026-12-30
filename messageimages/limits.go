package messageimages

import "github.com/yeomyeonggeori/blueprotocol/agentcontract"

// Meta refuses a request with more than 50 images. The rest of a request's room, once the
// person's images are in it, stays for the images the agent reads itself.
// https://dev.meta.ai/docs/media-understanding
const (
	MostPerRequest    = 48
	MostFromThePerson = 36
)

func WithFirstImages(parts []agentcontract.AgentPart, most int) []agentcontract.AgentPart {
	kept := []agentcontract.AgentPart{}
	imageCount := 0
	for _, part := range parts {
		if len(ImagePartsOf([]agentcontract.AgentPart{part})) == 0 {
			kept = append(kept, part)
			continue
		}
		if imageCount++; imageCount <= most {
			kept = append(kept, part)
			continue
		}
		if part.File != nil {
			kept = append(kept, agentcontract.AgentPart{Type: agentcontract.AgentPartTypeFile, File: part.File, Source: part.Source, Visibility: part.Visibility})
		}
	}
	return kept
}
