package toolproxy

import "strings"

type OptimizationStage string

const (
	StageBaseline  OptimizationStage = "baseline"
	StagePrompt    OptimizationStage = "prompt"
	StageNormalize OptimizationStage = "normalize"
	StageBatch     OptimizationStage = "batch"
)

func NormalizeStage(raw string) OptimizationStage {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(StageBaseline):
		return StageBaseline
	case string(StagePrompt):
		return StagePrompt
	case string(StageNormalize):
		return StageNormalize
	case string(StageBatch):
		return StageBatch
	default:
		return StageBaseline
	}
}

func (s OptimizationStage) AtLeast(target OptimizationStage) bool {
	return stageRank(s) >= stageRank(target)
}

func stageRank(stage OptimizationStage) int {
	switch NormalizeStage(string(stage)) {
	case StageBaseline:
		return 0
	case StagePrompt:
		return 1
	case StageNormalize:
		return 2
	case StageBatch:
		return 3
	default:
		return 0
	}
}
