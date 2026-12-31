package checks

import "context"

func smsStarts() []Check {
	return []Check{
		{Says: "refuses to start with codes by SMS for no country, and speaks of the countries",
			Rules: []string{"J22", "J28"}, Step: 11, Run: refusesSMSProject("sms-to-nowhere", "countr")},
		{Says: "refuses to start with codes by SMS for a country that does not exist, and names it",
			Rules: []string{"J22", "J28"}, Step: 11, Run: refusesSMSProject("sms-to-unknown-country", "xx")},
		{Says: "refuses to start in production with codes by SMS that no company carries, and says where to write it",
			Rules: []string{"J22", "B31"}, Step: 11, Run: refusesSMSProject("sms-without-company", "channels", "sms(")},
	}
}

// refusesSMSProject starts a project of the folder `auth/faults` with right settings: only its code is wrong.
func refusesSMSProject(name string, words ...string) func(context.Context, Witness) error {
	return onAuthWitness(func(ctx context.Context, witness Witness) error {
		settings := emailSettings(smtpsScheme, "127.0.0.1:9")
		settings["AUTH_KEY"] = authKey
		settings["ALPHA_SMS_URL"] = "http://127.0.0.1:9"

		output, err := startRefusal{settings: settings}.output(ctx, faultyWitness(witness, name))
		if err != nil {
			return err
		}

		return holdsSentenceWith(output, words...)
	})
}
