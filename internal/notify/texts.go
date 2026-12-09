package notify

import "github.com/noixdev/hortix/internal/config"

// texts are the strings of one language. The message formats take the agent
// name and, for job kinds, the job name.
type texts struct {
	titles   map[Kind]string
	messages map[Kind]string
	labels   labels
}

// labels name the fields of the text body.
type labels struct {
	time, host, job, run, status, err, expected, since, link string
}

// textsFor returns the strings of lang; an unknown language is English.
func textsFor(lang string) texts {
	if lang == config.LanguageDE {
		return texts{
			titles: map[Kind]string{
				KindRunFailed:       "Backup fehlgeschlagen",
				KindRunMissed:       "Backup ausgeblieben",
				KindRunRecovered:    "Backup wieder OK",
				KindAgentOffline:    "Host offline",
				KindAgentOnline:     "Host wieder online",
				KindRestoreFinished: "Wiederherstellung abgeschlossen",
				KindRestoreFailed:   "Wiederherstellung fehlgeschlagen",
				KindTest:            "Testbenachrichtigung",
			},
			messages: map[Kind]string{
				KindRunFailed:       "Das Backup von %s/%s ist fehlgeschlagen.",
				KindRunMissed:       "Das Backup von %s/%s ist zur geplanten Zeit nicht gelaufen.",
				KindRunRecovered:    "Das Backup von %s/%s war wieder erfolgreich.",
				KindAgentOffline:    "Der Host %s ist offline.",
				KindAgentOnline:     "Der Host %s ist wieder online.",
				KindRestoreFinished: "Die Wiederherstellung von %s/%s ist abgeschlossen.",
				KindRestoreFailed:   "Die Wiederherstellung von %s/%s ist fehlgeschlagen.",
				KindTest:            "Dies ist eine Testbenachrichtigung von Hortix.",
			},
			labels: labels{time: "Zeit", host: "Host", job: "Job", run: "Lauf", status: "Status", err: "Fehler",
				expected: "Erwartet", since: "Seit", link: "Link"},
		}
	}
	return texts{
		titles: map[Kind]string{
			KindRunFailed:       "Backup failed",
			KindRunMissed:       "Backup missed",
			KindRunRecovered:    "Backup OK again",
			KindAgentOffline:    "Host offline",
			KindAgentOnline:     "Host back online",
			KindRestoreFinished: "Restore finished",
			KindRestoreFailed:   "Restore failed",
			KindTest:            "Test notification",
		},
		messages: map[Kind]string{
			KindRunFailed:       "The backup of %s/%s failed.",
			KindRunMissed:       "The backup of %s/%s did not run when it was due.",
			KindRunRecovered:    "The backup of %s/%s succeeded again.",
			KindAgentOffline:    "The host %s is offline.",
			KindAgentOnline:     "The host %s is back online.",
			KindRestoreFinished: "The restore of %s/%s finished.",
			KindRestoreFailed:   "The restore of %s/%s failed.",
			KindTest:            "This is a test notification from Hortix.",
		},
		labels: labels{time: "Time", host: "Host", job: "Job", run: "Run", status: "Status", err: "Error",
			expected: "Expected", since: "Since", link: "Link"},
	}
}
