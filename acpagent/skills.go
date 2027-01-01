package acpagent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const workingDirectorySkillsPath = ".agents/skills"

func (openSession *session) instructionBundleLoader(workingDirectory string) func() agentcontract.InstructionBundle {
	return func() agentcontract.InstructionBundle {
		bundle, isHandedOver := openSession.handedOverInstructionBundle()
		if !isHandedOver && len(openSession.catalog.skills) == 0 {
			return workingDirectoryInstructionBundle(workingDirectory)
		}
		bundle.Skills = openSession.catalog.skills
		return bundle
	}
}

func skillsOfferedBy(ctx context.Context, session *mcp.ClientSession) ([]agentcontract.SkillInstruction, error) {
	if capabilities := session.InitializeResult().Capabilities; capabilities == nil || capabilities.Resources == nil {
		return nil, nil
	}
	skills := []agentcontract.SkillInstruction{}
	for resource, errorValue := range session.Resources(ctx, nil) {
		if errorValue != nil {
			return nil, errorValue
		}
		if skillInstruction, isSkill := agentcontract.SkillOfMeta(resource.Meta); isSkill {
			skillInstruction.ReadPrompt = textOfResource(session, resource.URI)
			skills = append(skills, skillInstruction)
		}
	}
	return skills, nil
}

func textOfResource(session *mcp.ClientSession, resourceURI string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		result, errorValue := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: resourceURI})
		if errorValue != nil {
			return "", errorValue
		}
		if len(result.Contents) == 0 {
			return "", errors.New("the catalog has no text at " + resourceURI)
		}
		return result.Contents[0].Text, nil
	}
}

func (openSession *session) handedOverInstructionBundle() (agentcontract.InstructionBundle, bool) {
	openSession.instructionBundleMutex.Lock()
	defer openSession.instructionBundleMutex.Unlock()
	return openSession.instructionBundle, openSession.hasInstructionBundle
}

func (openSession *session) adoptInstructionBundle(promptMeta map[string]any) {
	bundle, isHandedOver := instructionBundleOfMeta(promptMeta)
	if !isHandedOver {
		return
	}
	openSession.instructionBundleMutex.Lock()
	defer openSession.instructionBundleMutex.Unlock()
	openSession.instructionBundle = bundle
	openSession.hasInstructionBundle = true
}

func workingDirectoryInstructionBundle(workingDirectory string) agentcontract.InstructionBundle {
	skillFiles, _ := filepath.Glob(filepath.Join(workingDirectory, workingDirectorySkillsPath, "*", "SKILL.md"))
	bundle := agentcontract.InstructionBundle{}
	for _, skillFile := range skillFiles {
		skillInstruction, isReadable := skillInstructionOfFile(skillFile)
		if !isReadable {
			continue
		}
		bundle.Skills = append(bundle.Skills, skillInstruction)
		bundle.Sources = append(bundle.Sources, skillInstruction.Source)
	}
	return bundle
}

func skillInstructionOfFile(skillFile string) (agentcontract.SkillInstruction, bool) {
	content, errorValue := os.ReadFile(skillFile)
	if errorValue != nil {
		return agentcontract.SkillInstruction{}, false
	}
	frontMatter, body := splitFrontMatter(string(content))
	name := frontMatter["name"]
	if name == "" {
		name = filepath.Base(filepath.Dir(skillFile))
	}
	checksum := sha256.Sum256(content)
	return agentcontract.SkillInstruction{
		Name:        name,
		Description: frontMatter["description"],
		Prompt:      strings.TrimSpace(body),
		Source: agentcontract.InstructionSource{
			Path:      skillFile,
			SkillName: name,
			ByteSize:  len(content),
			SHA256:    hex.EncodeToString(checksum[:]),
		},
	}, true
}

func splitFrontMatter(content string) (map[string]string, string) {
	frontMatter := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	if !scanner.Scan() || strings.TrimSpace(scanner.Text()) != "---" {
		return frontMatter, content
	}
	consumed := len(scanner.Text()) + 1
	for scanner.Scan() {
		consumed += len(scanner.Text()) + 1
		line := strings.TrimSpace(scanner.Text())
		if line == "---" {
			return frontMatter, content[min(consumed, len(content)):]
		}
		key, value, isPair := strings.Cut(line, ":")
		if isPair {
			frontMatter[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return map[string]string{}, content
}
