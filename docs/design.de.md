# Modellauswahl und Speicherung

[English](design.md)

Prüfe vor jedem Aufruf die Identität und die Rechte für die angegebene ID. Verwende eine dauerhafte ID ohne Leerraum an den Rändern. Entferne vertrauliche Inhalte. Sende personenbezogene Daten nur an lokale Modelle oder an Modelle in Deutschland. Begrenze ausgehende Verbindungen auch im Netzwerk.

Mit AllowOwn hat ein gespeichertes eigenes Modell Vorrang. Fehlt es, gilt Config.Operator. Ohne AllowOwn ignoriert der Dienst eigene Modelle und Save liefert ErrForbidden. Remove löscht den Eintrag auch dann. Fehlen beide Modelle, liefert Resolve den Fehler ErrNoModel. Complete wählt bei jedem Aufruf neu. Bei einem Fehler wechselt der Dienst nie das Modell. Auch wenn die Antwort verloren geht, kann der Anbieter den Aufruf berechnen. Deshalb wiederholt der Dienst ihn nicht.

Nutze PostgreSQL ab Version 18 für uuidv7(). Führe Migrate als Eigentümer mit dem Recht zum Anlegen von Schemas und Tabellen aus. Setze public an die erste Stelle im Suchpfad. Reserviere ai_go_version und ai_rollback. Entziehe PUBLIC das Recht CREATE auf public. Die Anwendung braucht USAGE auf public sowie SELECT, INSERT, UPDATE und DELETE auf public.ai_models. Verwende eine eigene Rolle ohne Eigentumsrechte, Superuser, BYPASSRLS oder Zugriff auf die Migrationstabelle und das Schema für die Rücknahme. Migrate und Down verwenden dieselbe PostgreSQL-Sperre (Advisory Lock). So laufen Migrationen in derselben Datenbank nacheinander. Stoppe die Anwendung vor Down. Jeder Aufruf von Down nimmt eine Migration zurück. Migrate stellt sie wieder her.

Jede Transaktion setzt ai.subject_id lokal und filtert nach der ID. Die Datenbank erzwingt dieselbe Grenze. Wer SQL ausführen darf, kann die ID selbst setzen. Halte den Pool unter Kontrolle der Anwendung. Sichere den zufälligen Schlüssel mit 32 Byte pro Installation getrennt von der Datenbank. Bei Verlust musst du alle Zugangsdaten ersetzen. Beim Anlegen und beim Wechsel des Anbieters oder der Basisadresse brauchst du neue Zugangsdaten. Beim Modellwechsel kannst du sie weglassen.

Gib eine HTTPS-Adresse mit /v1 an. Bei Claude wird /v1 ergänzt, wenn die Adresse keinen Pfad hat. Der Client ergänzt /chat/completions oder /messages. Mit AllowLocalOperator erlaubst du für das Betreibermodell auch private Adressen und Loopback-Adressen. Nur mit dieser Option und einer solchen Adresse ist HTTP zulässig. Der Client prüft die Adresse bei jeder Verbindung. Öffentliche Adressen erfordern immer HTTPS. Der Client nutzt weder Weiterleitungen noch Proxys. Er begrenzt Antworten auf 4 MiB und wartet höchstens 60 Sekunden. Prüfe Fehler mit errors.Is. Lies Usage auch bei Ablehnung, Abbruch oder ungültiger Antwort. Ein fehlender Zähler bedeutet unbekannten Verbrauch. Schreibe keine Anfragen oder Antworten ins Protokoll.

Für strukturierte Antworten gibst du Schema.Name mit 1 bis 64 ASCII-Buchstaben, Ziffern, Unterstrichen oder Bindestrichen an. Schema.Fields enthält alle Pflichtfelder eines geschlossenen JSON-Objekts. Erlaubt sind string, integer, number und boolean. Mit einer leeren, initialisierten Map akzeptiert der Dienst nur das leere Objekt `{}`. Eine nil-Map ist ungültig. Andere Typen lehnt der Dienst vor dem Aufruf ab.

## Werkzeugaufrufe beantworten

Im [Beispiel ohne Netzwerkzugriff](../example_test.go) fragt der Benutzer nach dem Bestand an Stiften. Das Werkzeug `stock` verlangt das Textfeld `item`. Das Modell fordert mit der ID `a` den Bestand für `{"item":"pen"}` an. Die Anwendung prüft den Namen, die Argumente und die Leseberechtigung. Sie hängt die Nachricht des Assistenten und das Ergebnis mit ToolCallID `a` und Content `3` an. In der nächsten Runde bietet sie keine Werkzeuge an. Die Antwort lautet „Three pens remain.“

Gib jedem Werkzeug einen eindeutigen Namen nach den Regeln für Schemanamen. Für Fields gelten dieselben Regeln wie für geschlossene Objekte. Für Werkzeuge ohne Parameter lässt du Fields leer. Jeder Aufruf braucht eine ID, die weder leer ist noch nur aus Leerzeichen besteht, und genau ein JSON-Objekt in Arguments. Verwende durchgehend UTF-8. Prüfe Felder, Typen und Werte der übermittelten Argumente, bevor du jede einzelne Aktion erlaubst und ausführst.

Wenn Finish den Wert ToolRequested hat, übernimm Answer und ToolCalls in derselben Reihenfolge in eine Nachricht mit der Rolle `assistant`. Der Text ist optional. Hänge direkt danach für jede ID genau eine Nachricht mit der Rolle `tool` und einem Ergebnis in Content an. Leerzeichen allein reichen nicht. Die Reihenfolge der Ergebnisse ist frei. Die IDs müssen innerhalb dieser Gruppe eindeutig sein. Schließe den Verlauf mit der vollständigen Gruppe von Ergebnissen oder einer Benutzernachricht ab. Frühere Aufrufe dürfen Werkzeuge nennen, die du inzwischen nicht mehr anbietest. Die Anwendung verwaltet den Verlauf und entscheidet, wann sie aufhört.

Prüfe vor jedem Complete die Berechtigung für die ID und den zulässigen Verarbeitungsort. Entferne vertrauliche Daten aus Verlauf und Ergebnissen. Jede Runde wählt das Modell erneut aus und sendet höchstens eine Anfrage. Prüfe Usage auch bei Fehlern in jeder Runde. Bei ungültigem Verlauf oder fehlerhaften Werkzeugdefinitionen erhältst du schon vor der Auswahl ErrInvalid. Bei einem ungültigen Aufruf oder einem unbekannten Werkzeug verwirft die Bibliothek alle Aufrufe der Runde mit ErrAnswer. Bei Fehlern bleiben Answer und ToolCalls leer. Schema prüft nur die abschließende Antwort.

Gib bei Literalen für Request, Message und Result die Feldnamen an. Message und Result enthalten jetzt Slices. Vergleiche einzelne Felder und verwende stabile IDs als Schlüssel für Maps.

## Tageslimits für Tokens

Mit NewWithAdmission und `Admission{OperatorSubjects: []string{"demo"}}` erlaubst du das Betreibermodell nur für die genaue ID demo. Bei nil sind alle IDs erlaubt, bei einer leeren Liste keine. New lässt alle Prüfungen für den Zugriff auf das Betreibermodell und das Budget ausgeschaltet. Resolve zeigt die Auswahl ohne Prüfung oder Reservierung. Eigene Modelle haben weiter Vorrang. Wenn die ID für das gewählte Betreibermodell fehlt, liefert Complete ErrOperatorDenied. Bei ErrRefused hat der Anbieter die Antwort verweigert.

Admission kennt drei optionale Grenzen vom Typ `*int64`. InstallationLimit gilt für alle Aufrufe des Betreibermodells, OperatorLimit pro ID. OwnLimit zählt alle eigenen Modelle einer ID zusammen, auch wenn du Modell oder Schlüssel wechselst oder den Eintrag löschst. nil schaltet die jeweilige Grenze aus. Null sperrt jede positive Reservierung. Negative Werte sind ungültig. Sobald du eine Grenze setzt, brauchst du Admission.Store. Nutze eine Datenbank pro Installation und dieselben Einstellungen in allen Prozessen. Ohne aktive Grenze für die gewählte Quelle erfasst der Dienst keinen Verbrauch.

Gib der Rolle der Anwendung SELECT, INSERT und UPDATE auf public.ai_operator_totals, public.ai_subject_totals und public.ai_reservations. Entziehe ihr DELETE. Nur die Gesamtsumme des Betreibers ist für alle IDs sichtbar. Reserviere ai_budget_rollback für Budgets und ai_rollback für Modelle. Sperre beide Schemas für die Anwendung.

Vor dem Aufruf reserviert der Dienst ein Token pro Byte der JSON-Anfrage samt Struktur und Schema sowie MaxTokens für die Ausgabe. Er prüft zuerst die Installation. ErrInstallationLimit, ErrOperatorLimit und ErrOwnLimit zeigen, welche Grenze greift. Der Anbieter kann mehr oder weniger Tokens zählen. Der Dienst bucht die Differenz vollständig am ursprünglichen UTC-Tag, auch bei verweigerten, gekürzten oder ungültigen Antworten. Die Grenzen garantieren deshalb keinen Höchstbetrag für die Rechnung.

Bewahre die Reservierungs-ID aus CompleteWithReservation zusammen mit der berechtigten ID auf. Eine leere Reservierungs-ID bedeutet, dass es keine Reservierung gab. Prüfe mit errors.Is auf ErrAccounting, auch wenn ein weiterer Fehler vorliegt. Scheitert die Reservierung oder Buchung an einem Abbruch oder einer Zeitüberschreitung, erkennt errors.Is zusätzlich context.Canceled oder context.DeadlineExceeded. Geht die Bestätigung der Datenbank beim Reservieren verloren, gibt der Dienst die bekannte Reservierungs-ID mit ErrAccounting zurück und sendet keine Anfrage. Die Reservierung kann trotzdem bestehen. Buche für Ein- und Ausgabe jeweils null Tokens nur dann, wenn du sicher weißt, dass keine Anfrage versandt wurde.

Bei Claude zählt Usage.Input neben der normalen Eingabe auch die Tokens, die Claude in den Cache schreibt oder daraus liest. Fehlende Cache-Zähler zählen als null. Fehlt der Grundwert, ist ein Zähler ungültig oder läuft die Summe über, bleibt die Eingabe unbekannt. Wiederhole eine frühere Buchung nur mit den ursprünglich erfassten Werten, auch wenn damals die Tokens aus dem Cache fehlten.

Fehlen Verbrauchswerte, bleibt die Reservierung unbefristet bestehen. Sobald beide Werte feststehen, rufe BudgetStore.Settle mit neuem Kontext, denselben IDs und beiden Werten auf. Auch wenn die Buchung einen Fehler meldet, kann die Datenbank die Werte bereits gespeichert haben. Rufe BudgetStore.Settle dann mit denselben Werten erneut auf. Der Verbrauch zählt nur einmal. Andere Werte führen zu ErrSettlementConflict. Wiederhole dafür nie den Modellaufruf.

## Eine Modellfunktion prüfen

Prüfe die Berechtigung und den Verarbeitungsort vor jedem Aufruf. Mit `service.CheckCapability(ctx, id, ai.CapabilityJSONSchema, 0)` forderst du genau `{"value":7}` an. Mit `ai.CapabilityTools` erwartest du einen einzigen Aufruf von `record_value` mit denselben Argumenten. Der Dienst sendet nur das erfundene Beispiel und führt kein Werkzeug aus. Er wählt das Modell jedes Mal neu und prüft die üblichen Zugriffsrechte und Budgets. Beide Tests zusammen können zwei kostenpflichtige Anfragen auslösen. Auch bei unbrauchbaren Antworten können Kosten für Ein- und Ausgabe anfallen.

Null erlaubt 1.024 Ausgabetokens. Ein positiver Wert gilt unverändert. Negative Werte und unbekannte Funktionen führen zu ErrInvalid. Das Modell kann Ausgabetokens zum Nachdenken verbrauchen. Bei ErrTruncated, ErrRefused oder ErrAnswer bleibt das Ergebnis offen.

Lies Diagnostic.Status und den Fehler zusammen. Supported bestätigt nur dieses Beispiel für die gemeldete Quelle und den Anbieter. Unsupported verlangt eine ausdrückliche Ablehnung und liefert ErrProvider. Bei OpenAI-kompatiblen Anbietern erkennen wir HTTP 400 mit invalid_request_error und unsupported_parameter für das angeforderte Feld response_format oder tools sowie unsupported_value für response_format.type. Bei allgemeinen Ablehnungen von Claude und mehrdeutigen Fehlern bleibt das Ergebnis offen. Der Dienst wertet keine Fehlertexte aus.

Lies Usage auch bei Fehlern. Ein fehlender Zähler bedeutet unbekannten Verbrauch. Bewahre ReservationID zusammen mit der berechtigten ID für die spätere Abrechnung auf. ErrAccounting kann bei jedem Ergebnis auftreten. Wiederhole die Prüfung niemals zur Abrechnung.

## Eigenes Modell einrichten

Aktiviere AllowOwn und übergib `ai.Postgres{Pool: runtimePool}` und `ai.NewSecret(string(keyBytes))` an New. Speichere das Modell mit Save und Credentials. Mit Settings liest du Model und HasKey aus. Wenn du bei unverändertem Anbieter und Endpunkt das Feld Key weglässt, bleibt der bisherige Schlüssel erhalten. Ein ausdrücklich leerer Schlüssel wie `ai.NewSecret("")` ist ungültig. Mit Remove löschst du den Eintrag.

Für eine strukturierte Antwort kannst du Request.Schema auf `&ai.Schema{Name: "decision", Fields: map[string]string{"accept": "boolean"}}` setzen. Schreibe ganze Zahlen in Feldern vom Typ integer ohne Dezimalpunkt und Exponenten. Eine optionale Systemnachricht steht am Anfang. Gib mit MaxTokens eine positive Obergrenze für die Anzahl der Ausgabetokens an.

ErrRefused bedeutet, dass der Anbieter die Antwort verweigert hat. Bei ErrTruncated ist die Antwort unvollständig, bei ErrAnswer ungültig. ErrProvider meldet einen Fehler des Anbieters und ErrTransport einen Verbindungsfehler. Bei einem Abbruch oder einer Zeitüberschreitung erhältst du den entsprechenden Fehler aus dem Paket context.

## Betreibermodell einrichten

Für einen lokalen Server setzt du `Operator` auf `&ai.Credentials{Model: ai.Model{Provider: ai.OpenAI, Endpoint: "http://127.0.0.1:8080/v1", Name: "demo"}}` und `AllowLocalOperator: true`. Ohne Key entfällt der Header Authorization. Ein ausdrücklich leerer Schlüssel ist ungültig. Bei OpenAI sendet der Dienst einen angegebenen Schlüssel als Bearer-Token. Claude und eigene Modelle erfordern einen Schlüssel.

Beide Schalter für lokale Ziele haben den Typ bool und stehen anfangs auf false. HTTP überträgt Schlüssel und Nachrichten im Klartext. Nur das Betreibermodell darf HTTP nutzen, sofern alle Adressen privat oder Loopback-Adressen sind. Mit `AllowOwn: true, AllowLocalOwn: true` erlaubst du Nutzern, HTTPS-Anfragen an interne Dienste zu richten. Begrenze ausgehende Verbindungen auch im Netzwerk. AllowLocalOperator gilt nur für das Betreibermodell.

Mit `OperatorReasoningEffort: "high"` legst du fest, wie viel Aufwand das Betreibermodell fürs Nachdenken betreiben soll. Eine leere Zeichenkette überlässt die Wahl dem Anbieter. Für beide Protokolle kannst du low, medium, high, xhigh und max einstellen, für OpenAI auch minimal und none. Prüfe, welche Stufen das Modell unterstützt. OpenAI erhält reasoning_effort und max_completion_tokens, Claude erhält output_config.effort und max_tokens. Prüfe bei kompatiblen Servern, ob die Ausgabegrenze greift. Rechne bei ErrTruncated zuerst den Verbrauch ab. Du kannst einen weiteren kostenpflichtigen Aufruf mit höherer Grenze freigeben. Der Dienst wiederholt die Anfrage nie von selbst.

Bedeutet null in deiner App unbegrenzt, übergib nil als Tagesgrenze. Für den Wert daily vom Typ int64 kannst du mit `var budget *int64` beginnen und `if daily != 0 { budget = &daily }` verwenden. Ein Zeiger auf null sperrt Aufrufe.

## Einen Entwurf prüfen

Prüfe zuerst Berechtigung, Ziel und Verarbeitungsort. Mit AllowOwn kannst du `service.CheckOwnCapability(ctx, id, draft, ai.CapabilityJSONSchema, 0)` aufrufen. Beim ersten Test und bei einem Wechsel von Anbieter oder Endpunkt brauchst du einen Schlüssel. Ändert sich nur der Modellname, kannst du Key weglassen. Der Dienst nutzt dann den gespeicherten Schlüssel derselben ID. Er speichert den Entwurf nicht und wechselt nie zu einem anderen Modell. Es gelten dieselben Beispiele und Ausgabegrenzen. Rechne den Verbrauch mit ReservationID und Usage wie beim gespeicherten Modell über OwnLimit ab.

Benenne in Config und Diagnostic die Felder. Übersetze zuerst Status. Nenne bei Unsupported die abgelehnte Funktion aus Capability. Gib bei Inconclusive mit Reason einen Hinweis. Bei Erfolg oder lokalen Fehlern bleibt Reason leer. Prüfe den Fehler gesondert, auch auf ErrAccounting.

| Reason | Hinweis |
| --- | --- |
| `key_refused` | Prüfe den Zugangsschlüssel. |
| `model_unknown` | Prüfe den Modellnamen. |
| `unreachable` | Die Namensauflösung oder der Verbindungsaufbau ist fehlgeschlagen. |
| `feature_unsupported` | Der Anbieter lehnt die Funktion ab. |
| `provider_limit` | Prüfe beim Anbieter die Grenze für Anfragen oder Verbrauch. |
| `unclear` | Die Antwort lässt offen, ob das Modell die Funktion unterstützt. |

## Schlüssel einem Konto zuordnen

Verwende für einen gemeinsamen Bereich dessen ID als Subjekt. Als Lieferant des Schlüssels gilt das angemeldete Konto. Prüfe in deiner Anwendung für jeden Vorgang die Berechtigung. Beide IDs müssen dauerhaft und eindeutig sein. Verwende nicht leere UTF-8-Zeichenfolgen ohne NUL und ohne Leerraum am Anfang oder Ende. Die IDs müssen exakt übereinstimmen.

1. Speichere einen neuen Schlüssel mit `service.SaveWithSupplier(ctx, bereich, konto, zugang)`. Fehlt Key, bleiben Schlüssel und Zuordnung erhalten, auch wenn jemand anderes das Modell bearbeitet. Wer den Schlüssel mit Save ersetzt, hebt die Zuordnung auf.
2. Lies beides mit `einstellungen, lieferant, err := service.SettingsWithSupplier(ctx, bereich)`. Ein leerer Lieferant bedeutet, dass die Zuordnung fehlt oder keine Einstellungen sichtbar sind.
3. Prüfe das Modell mit `service.CheckCapabilityForSupplier(ctx, bereich, konto, ai.CapabilityTools, 0)` oder den Entwurf mit `service.CheckOwnCapabilityForSupplier(ctx, bereich, konto, entwurf, ai.CapabilityTools, 0)`. Beide Aufrufe verlangen eine gültige Konto-ID. Fehlt beim gespeicherten Schlüssel die Zuordnung oder gehört er zu einem anderen Konto, erhältst du ErrForbidden. Das gilt auch für Entwürfe ohne eigenen Schlüssel. Es entstehen weder Anfragen noch Kosten. Für Entwürfe mit Schlüssel und für Betreibermodelle gelten die bisherigen Prüfungen.

Ältere Schlüssel funktionieren mit den bisherigen Aufrufen weiter. Sie bestehen keine Prüfung der Zuordnung und bleiben beim Löschen nach Konto erhalten. Prüfe die Berechtigung und ersetze den Schlüssel mit SaveWithSupplier oder entferne das Modell mit Remove. Eigene Speicher können die Zuordnung beim Löschen über Record.SupplierID lesen.

## Modelle beim Austritt entfernen

Sperre weitere Schreibzugriffe des Kontos und warte auf laufende Schreibvorgänge. Prüfe die Berechtigung zum Löschen gesondert. Beide Aufrufe funktionieren auch bei deaktivierten eigenen Modellen. Du kannst sie wiederholen. Budgets und Schlüssel, die ein anderes Konto ersetzt hat, bleiben erhalten.

- Verlässt jemand einen Bereich, rufe am Postgres-Speicher der Anwendung `store.RemoveForSupplier(ctx, bereich, konto)` auf.
- Beim Löschen eines Kontos verwende `cleanup := ai.PostgresCleanup{Pool: cleanupPool}` und rufe `cleanup.RemoveAllForSupplier(ctx, konto)` auf.

Halte cleanupPool vom normalen Betrieb getrennt. Verwende eine eigene Anmelderolle mit BYPASSRLS ohne Eigentumsrechte, Superuser-Rechte, geerbte oder sonstige Berechtigungen. Gib ihr nur USAGE auf public sowie DELETE und SELECT (supplier_id) auf public.ai_models. Die Transaktion setzt row_security lokal auf off. So führt eine unbeabsichtigte Filterung zum Fehler.

## Zuordnung einführen und zurücknehmen

Führe vor dem Einsatz der neuen Clients Migrate aus. Stoppe vor der ersten Zuordnung alle schreibenden Clients der Version v0.2.0. Sie können einen Schlüssel ersetzen, ohne die Zuordnung zu löschen. Vergib die Rechte zum Löschen nach der Migration.

Stoppe vor der Rücknahme alle Clients. Das erste Down entfernt den Index. Das zweite sichert bekannte Zuordnungen im privaten Schema ai_supplier_rollback und entfernt die Spalte. Nur der Eigentümer darf auf das Schema zugreifen. Weitere Aufrufe verschieben erst die Budgets und dann die Modelle. Migrate stellt die Zuordnung nur bei gleicher Modell-ID und unverändertem verschlüsseltem Schlüssel wieder her. Vergib vor dem nächsten Löschen das Leserecht auf die Spalte erneut.
