package route

import (
	"encoding/json"
	"errors"
)

var ErrCalculationLimit = errors.New("route calculation exceeds supported complexity")

// Limits bound work, not business semantics. Exceeding any limit aborts the
// entire calculation; candidates and explanations are never truncated.
type WorkLimits struct{ ReplacementDepth, ReplacementVisits, EvidenceSteps, Tasks, Candidates, ResponseBytes int }

func DefaultWorkLimits() WorkLimits {
	return WorkLimits{ReplacementDepth: 64, ReplacementVisits: 20000, EvidenceSteps: 100000, Tasks: 1000, Candidates: 10000, ResponseBytes: 2 << 20}
}

type workBudget struct {
	limits                           WorkLimits
	visits, steps, tasks, candidates int
}

func newWorkBudget(limits WorkLimits) (*workBudget, error) {
	if limits == (WorkLimits{}) {
		limits = DefaultWorkLimits()
	}
	if limits.ReplacementDepth < 1 || limits.ReplacementVisits < 1 || limits.EvidenceSteps < 1 || limits.Tasks < 1 || limits.Candidates < 1 || limits.ResponseBytes < 1 {
		return nil, ErrInvalidRequest
	}
	return &workBudget{limits: limits}, nil
}
func (b *workBudget) visit(depth int) error {
	b.visits++
	if depth > b.limits.ReplacementDepth || b.visits > b.limits.ReplacementVisits {
		return ErrCalculationLimit
	}
	return nil
}
func (b *workBudget) evidence(steps int) error {
	if steps > b.limits.EvidenceSteps-b.steps {
		return ErrCalculationLimit
	}
	b.steps += steps
	return nil
}
func (b *workBudget) task(task Task) error {
	b.tasks++
	b.candidates += len(task.CandidateUserIDs)
	if b.tasks > b.limits.Tasks || b.candidates > b.limits.Candidates {
		return ErrCalculationLimit
	}
	for _, e := range task.Evidence {
		for _, path := range e.Paths {
			if err := b.evidence(len(path)); err != nil {
				return err
			}
		}
	}
	return nil
}
func (b *workBudget) result(result Result) error {
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if len(body) > b.limits.ResponseBytes {
		return ErrCalculationLimit
	}
	return nil
}

func (c Calculator) checkResult(result Result) (Result, error) {
	budget, err := newWorkBudget(c.Limits)
	if err != nil {
		return Result{}, err
	}
	if err := budget.result(result); err != nil {
		return Result{}, err
	}
	return result, nil
}
