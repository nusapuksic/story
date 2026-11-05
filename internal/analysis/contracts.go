package analysis

import "github.com/nusapuksic/story/internal/taskcontract"

// Keep the analysis API stable while CLI, recovery and portable verification
// share the same pure task-contract implementation without service cycles.
type Citation = taskcontract.Citation
type Dependency = taskcontract.Dependency
type Contract = taskcontract.Contract

const (
	ContractVersion    = taskcontract.ContractVersion
	InstructionVersion = taskcontract.InstructionVersion
	MaxSubmissionBytes = taskcontract.MaxSubmissionBytes
	ResultVersion      = taskcontract.ResultVersion
	maxResultItems     = taskcontract.MaxResultItems
	maxResultTextBytes = taskcontract.MaxResultTextBytes
)

func NewContract(kind, logicalKey, chapterID, sourceSig, contextSig string, evidence []Citation, dependencies []Dependency) (Contract, error) {
	return taskcontract.NewContract(kind, logicalKey, chapterID, sourceSig, contextSig, evidence, dependencies)
}

func Instruction(contract Contract) string        { return taskcontract.Instruction(contract) }
func DecodeContract(raw string) (Contract, error) { return taskcontract.DecodeContract(raw) }
func ValidateResult(contract Contract, data []byte) error {
	return taskcontract.ValidateResult(contract, data)
}
