package events

// Event types the open-source engine publishes. A host binary registers its own at boot.
const (
	DocumentCreated     = "document.created"
	DocumentUpdated     = "document.updated"
	DocumentDeleted     = "document.deleted"
	UserSignedUp        = "user.signed_up"
	ErrorRaised         = "error.raised"
	PaymentSucceeded    = "payment.succeeded"
	PaymentFailed       = "payment.failed"
	PluginStatusChanged = "plugin.status_changed"
	ProjectCreated      = "project.created"
	ProjectUpdated      = "project.updated"
	// TestPing is sent by "Send test event" in the console. It is delivered only to the plugin asked.
	TestPing = "test.ping"
)

func init() {
	MustRegisterType(DocumentCreated, ScopeProject, "A record was created in a model.")
	MustRegisterType(DocumentUpdated, ScopeProject, "A record was changed.")
	MustRegisterType(DocumentDeleted, ScopeProject, "A record was deleted.")
	MustRegisterType(UserSignedUp, ScopeProject, "Someone signed up to the project.")
	MustRegisterType(ErrorRaised, ScopeProject, "A request to the project failed with an error.")
	MustRegisterType(PaymentSucceeded, ScopeProject, "A payment was confirmed by the provider.")
	MustRegisterType(PaymentFailed, ScopeProject, "A payment failed or was cancelled.")
	MustRegisterType(PluginStatusChanged, ScopeSystem, "A plugin started, stopped or failed.")
	MustRegisterType(ProjectCreated, ScopeSystem, "A project was created.")
	MustRegisterType(ProjectUpdated, ScopeSystem, "A project's settings were changed.")
	MustRegisterType(TestPing, ScopeProject, "A test event sent from the console.")
}
