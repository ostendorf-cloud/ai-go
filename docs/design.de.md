# Modellauswahl und Speicherung

[English](design.md)

Prüfe vor jedem Aufruf die Identität und die Rechte für die angegebene ID. Verwende eine dauerhafte ID ohne Leerraum an den Rändern. Entferne vertrauliche Inhalte. Sende personenbezogene Daten nur an lokale Modelle oder an Modelle in Deutschland. Begrenze ausgehende Verbindungen auch im Netzwerk.

Mit AllowOwn hat ein gespeichertes eigenes Modell Vorrang. Fehlt es, gilt Config.Operator. Ohne AllowOwn ignoriert der Dienst eigene Modelle und Save liefert ErrForbidden. Remove löscht den Eintrag auch dann. Fehlen beide Modelle, liefert Resolve den Fehler ErrNoModel. Complete wählt bei jedem Aufruf neu. Bei einem Fehler wechselt der Dienst nie das Modell. Auch wenn die Antwort verloren geht, kann der Anbieter den Aufruf berechnen. Deshalb wiederholt der Dienst ihn nicht.

Nutze PostgreSQL ab Version 18 für uuidv7(). Führe Migrate als Eigentümer mit dem Recht zum Anlegen von Schemas und Tabellen aus. Setze public an die erste Stelle im Suchpfad. Reserviere ai_go_version und ai_rollback. Entziehe PUBLIC das Recht CREATE auf public. Die Anwendung braucht USAGE auf public sowie SELECT, INSERT, UPDATE und DELETE auf public.ai_models. Verwende eine eigene Rolle ohne Eigentumsrechte, Superuser, BYPASSRLS oder Zugriff auf die Migrationstabelle und das Schema für die Rücknahme. Stoppe die Anwendung vor Down. Down verschiebt die Tabelle in ein privates Schema. Migrate stellt sie wieder her.

Jede Transaktion setzt ai.subject_id lokal und filtert nach der ID. Die Datenbank erzwingt dieselbe Grenze. Wer SQL ausführen darf, kann die ID selbst setzen. Halte den Pool unter Kontrolle der Anwendung. Sichere den zufälligen Schlüssel mit 32 Byte pro Installation getrennt von der Datenbank. Bei Verlust musst du alle Zugangsdaten ersetzen. Beim Anlegen und beim Wechsel des Anbieters oder der Basisadresse brauchst du neue Zugangsdaten. Beim Modellwechsel kannst du sie weglassen.

Gib eine HTTPS-Adresse mit /v1 an. Der Client ergänzt /chat/completions oder /messages. Mit AllowLocalOperator erlaubst du für das Betreibermodell auch private Adressen und Loopback-Adressen. Nur mit dieser Option und einer solchen Adresse ist HTTP zulässig. Der Client prüft die Adresse bei jeder Verbindung. Öffentliche Adressen erfordern immer HTTPS. Der Client nutzt weder Weiterleitungen noch Proxys. Er begrenzt Antworten auf 4 MiB und wartet höchstens 60 Sekunden. Prüfe Fehler mit errors.Is. Lies Usage auch bei Ablehnung, Abbruch oder ungültiger Antwort. Ein fehlender Zähler bedeutet unbekannten Verbrauch. Schreibe keine Anfragen oder Antworten ins Protokoll.

Für strukturierte Antworten gibst du Schema.Name mit 1 bis 64 ASCII-Buchstaben, Ziffern, Unterstrichen oder Bindestrichen an. Schema.Fields enthält alle Pflichtfelder eines geschlossenen JSON-Objekts. Erlaubt sind string, integer, number und boolean. Andere Typen lehnt der Dienst vor dem Aufruf ab.

## Geplante Erweiterungen

Nachrichten können Werkzeugaufrufe und passende Ergebnisse über eine ID verbinden. Die Anwendung prüft die Rechte und führt Werkzeuge aus. Eine optionale Prüfung kann das Betreibermodell auf bestimmte IDs beschränken. Sie reserviert geschätzte Eingabe und maximale Ausgabe gemeinsam für beide Tageslimits in UTC, pro Installation und pro ID. Eigene Modelle erhalten ein getrenntes optionales Budget. Auch unbrauchbare Antworten zählen mit dem gemeldeten Verbrauch. Bei fehlenden Angaben, Abbruch oder Buchungsfehler bleibt die Reservierung bis zur Klärung bestehen. Wiederhole die Buchung mit derselben Reservierungs-ID ohne neuen Modellaufruf. Synthetische Tests prüfen Schemas und Werkzeuge ohne Nutzerdaten mit derselben Auswahl, Netzwerkprüfung und Abrechnung.

## Eigenes Modell einrichten

Aktiviere AllowOwn und übergib `ai.Postgres{Pool: runtimePool}` und `ai.NewSecret(string(keyBytes))` an New. Speichere das Modell mit Save und Credentials. Mit Settings liest du Model und HasKey aus. Wenn du bei unverändertem Anbieter und Endpunkt das Feld Key weglässt, bleibt der bisherige Schlüssel erhalten. Ein ausdrücklich leerer Schlüssel wie `ai.NewSecret("")` ist ungültig. Mit Remove löschst du den Eintrag.

Für eine strukturierte Antwort kannst du Request.Schema auf `&ai.Schema{Name: "decision", Fields: map[string]string{"accept": "boolean"}}` setzen. Schreibe ganze Zahlen in Feldern vom Typ integer ohne Dezimalpunkt und Exponenten. Eine optionale Systemnachricht steht am Anfang. Die letzte Nachricht muss vom Benutzer stammen. Gib mit MaxTokens eine positive Obergrenze für die Anzahl der Ausgabetokens an.

ErrRefused bedeutet, dass der Anbieter die Antwort verweigert hat. Bei ErrTruncated ist die Antwort unvollständig, bei ErrAnswer ungültig. ErrProvider meldet einen Fehler des Anbieters und ErrTransport einen Verbindungsfehler. Bei einem Abbruch oder einer Zeitüberschreitung erhältst du den entsprechenden Fehler aus dem Paket context.
