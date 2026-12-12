package schema

// Request sent from the server to the client
// to register a new capability.
type RegisterCapabilityRequest struct {
	RequestMessage
	Params RegistrationParams `json:"params"`
}

type RegisterCapabilityResponse struct {
	ResponseMessage
}

type RegistrationParams struct {
	Registrations []Registration `json:"registrations"`
}

/**
 * General parameters to register for a capability.
 */
type Registration struct {
	/**
	 * The id used to register the request. The id can be used to deregister
	 * the request again.
	 */
	ID string `json:"id"`

	/**
	 * The method / capability to register for.
	 */
	Method string `json:"method"`

	/**
	 * Options necessary for the registration.
	 */
	RegisterOptions LSPAny `json:"registerOptions,omitempty"`
}
