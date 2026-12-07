package coordination

// WorkRequest is deliberately local: no parent, peer, worker, project, native
// selector or input digest can be supplied by a coding agent.
type WorkRequest struct {
	Key   string    `json:"work_key"`
	Scope string    `json:"scope"`
	Needs WorkNeeds `json:"needs"`
}

// WorkRequestReceipt omits placement identities and peer inventory. Even after
// placement, retrying intake never grants the requester an execution permit.
type WorkRequestReceipt struct {
	Contract           string `json:"contract"`
	Assignment         string `json:"assignment_id"`
	Key                string `json:"work_key"`
	Scope              string `json:"scope"`
	State              string `json:"state"`
	ExecutionAdmission bool   `json:"execution_admission"`
}

func RequestReceipt(a WorkAssignment) WorkRequestReceipt {
	return WorkRequestReceipt{Contract: AssignmentContract, Assignment: a.ID, Key: a.Spec.Key, Scope: a.Spec.Scope, State: a.State}
}
