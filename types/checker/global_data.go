package checker

import "github.com/elk-language/elk/ds"

type State uint8

const (
	SuccessState State = iota
	FailureState
)

// Global data shared between all typechecker instances used to check
// a particular program.
type GlobalData struct {
	ASTCache ASTCache // stores the ASTs of parsed source code files
	state    *ds.MutexBox[State]
}

func NewGlobalData(astCache ASTCache) *GlobalData {
	return &GlobalData{
		ASTCache: astCache,
		state:    ds.NewMutexBox(SuccessState),
	}
}
