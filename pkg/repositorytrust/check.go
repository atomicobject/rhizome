package repositorytrust

// AskPerson ends every refusal. Agents that read only "run rzm trust" answered
// its prompt themselves, through a fake terminal.
const AskPerson = "Only a person may do that, in their own terminal; an agent should ask them to"

// DenialReason explains why checkout may not run its what, or returns "".
// Callers pass the folder `rzm trust` records, never a Git-derived parent.
func DenialReason(checkout, what string, trusted func(string) (bool, error)) string {
	ok, err := trusted(checkout)
	if err != nil {
		return "repository trust could not be read: " + err.Error()
	}
	if !ok {
		return "this repository is not trusted; run `rzm trust` in " + checkout + " to let its " + what + " run. " + AskPerson
	}
	return ""
}
