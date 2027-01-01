package types

// InvocationReceipt is the immutable replay value on a subcall Report. The
// Cast carries its start fields, so boot can close even a lost worker.
type InvocationReceipt struct {
	BatchID                string   `json:"batch_id"`
	BatchIndex             int      `json:"batch_index"`
	BatchSize              int      `json:"batch_size"`
	DeadlineUnixMs         int64    `json:"deadline_unix_ms"`
	EvaluatorDigest        string   `json:"evaluator_digest,omitempty"`
	InvocationID           string   `json:"invocation_id"`
	ActivationMethodDigest string   `json:"activation_method_digest,omitempty"`
	ParentInvocationID     string   `json:"parent_invocation_id"`
	CastID                 string   `json:"cast_id"`
	ReportID               string   `json:"report_id,omitempty"`
	Kind                   string   `json:"kind"`
	MethodRef              string   `json:"method_ref,omitempty"`
	MethodDigest           string   `json:"method_digest"`
	Author                 string   `json:"author,omitempty"`
	InputDigest            string   `json:"input_digest"`
	ObjectiveDigest        string   `json:"objective_digest"`
	ModelID                string   `json:"model_id,omitempty"`
	Provider               string   `json:"provider,omitempty"`
	ModelDigest            string   `json:"model_digest,omitempty"`
	Role                   string   `json:"role,omitempty"`
	Grants                 []string `json:"grants,omitempty"`
	Labels                 []string `json:"labels,omitempty"`
	OutputDigest           string   `json:"output_digest,omitempty"`
	Output                 string   `json:"output,omitempty"`
	Error                  string   `json:"error,omitempty"`
	Partial                bool     `json:"partial,omitempty"`
	CacheHit               bool     `json:"cache_hit,omitempty"`
	ElapsedMs              int64    `json:"elapsed_ms"`
	InputTokens            int      `json:"input_tokens"`
	OutputTokens           int      `json:"output_tokens"`
	CachedTokens           int      `json:"cached_tokens"`
	ShadowCostUnits        int64    `json:"shadow_cost_units"`
	WeightZero             string   `json:"weight_zero,omitempty"`
}
