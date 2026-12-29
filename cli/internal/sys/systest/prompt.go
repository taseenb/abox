package systest

import (
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// FakePrompter answers from Answers in order and records the questions; none left is sys.ErrNoTerminal; Fail wins.
type FakePrompter struct {
	Answers     []string
	Questions   []string
	Fail        error
	Unavailable bool
}

func (f *FakePrompter) next(question string) (string, error) {
	f.Questions = append(f.Questions, question)
	if f.Fail != nil {
		return "", f.Fail
	}
	if len(f.Answers) == 0 {
		return "", sys.ErrNoTerminal
	}
	answer := f.Answers[0]
	f.Answers = f.Answers[1:]
	return answer, nil
}

func (f *FakePrompter) Ask(question string) (string, error) { return f.next(question) }

func (f *FakePrompter) Password(question string) (secret.Secret, error) {
	answer, err := f.next(question)
	if err != nil {
		return secret.Secret{}, err
	}
	return secret.FromString(answer), nil
}

func (f *FakePrompter) Available() bool { return !f.Unavailable }
