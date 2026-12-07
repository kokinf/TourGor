package maintenance

import (
	"context"
	"errors"
	"flag"
	"io"
	"strings"
	"tourgor/internal/service"

	"github.com/google/uuid"
)

// Читает ограниченную строку пароля, сохраняя пробелы
func Password(input io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(input, 1025))
	if err != nil || len(data) > 1024 {
		return "", errors.New("cannot read bounded password input")
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if strings.ContainsAny(password, "\r\n") {
		return "", errors.New("password must occupy one input line")
	}
	return password, nil
}

// Проверяет аргументы и выполняет обслуживающую команду
func Execute(ctx context.Context, s *service.Service, args []string, input io.Reader) error {
	if len(args) == 0 {
		return errors.New("expected create-staff, reset-staff-password, grant-documents, revoke-documents, reconcile-booking or import-legacy-document")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch args[0] {
	case "import-legacy-document":
		document := flags.String("document-id", "", "legacy document UUID")
		owner := flags.String("owner-id", "", "verified owner UUID")
		directory := flags.String("source-root", "", "read-only source directory")
		relative := flags.String("source-file", "", "relative source path inside source-root")
		name := flags.String("original-filename", "", "safe download filename")
		kind := flags.String("doc-type", "", "passport, international_passport or other")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return errors.New("invalid legacy document arguments")
		}
		id, err := uuid.Parse(*document)
		if err != nil || id == uuid.Nil {
			return errors.New("invalid document UUID")
		}
		ownerID, err := uuid.Parse(*owner)
		if err != nil || ownerID == uuid.Nil {
			return errors.New("invalid owner UUID")
		}
		file, err := OpenLegacySource(*directory, *relative)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = s.ImportLegacyDocument(ctx, id, ownerID, *kind, *name, file)
		return err
	case "reconcile-booking":
		booking := flags.String("booking-id", "", "legacy booking UUID")
		departure := flags.String("departure-id", "", "matching departure UUID")
		passengers := flags.String("passenger-ids", "", "comma-separated verified owner passenger UUIDs")
		reason := flags.String("reason", "", "operator verification evidence, 5–500 characters")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return errors.New("invalid reconciliation arguments")
		}
		bookingID, err := uuid.Parse(*booking)
		if err != nil {
			return errors.New("invalid booking UUID")
		}
		departureID, err := uuid.Parse(*departure)
		if err != nil {
			return errors.New("invalid departure UUID")
		}
		ids := []uuid.UUID{}
		for _, raw := range strings.Split(*passengers, ",") {
			id, err := uuid.Parse(strings.TrimSpace(raw))
			if err != nil {
				return errors.New("invalid passenger UUID")
			}
			ids = append(ids, id)
		}
		return s.ReconcileLegacyBooking(ctx, bookingID, departureID, ids, *reason)
	case "create-staff":
		email := flags.String("email", "", "staff email")
		name := flags.String("name", "", "full name")
		role := flags.String("role", "", "admin or manager")
		stdin := flags.Bool("password-stdin", false, "read password from standard input")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || !*stdin {
			return errors.New("create-staff requires -email, -name, -role and -password-stdin; password arguments are forbidden")
		}
		password, err := Password(input)
		if err != nil {
			return err
		}
		return s.CreateStaff(ctx, *email, *name, password, *role)
	case "reset-staff-password":
		user := flags.String("user-id", "", "active staff UUID")
		stdin := flags.Bool("password-stdin", false, "read new password from standard input")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || !*stdin {
			return errors.New("reset-staff-password requires -user-id and -password-stdin; password arguments are forbidden")
		}
		id, err := uuid.Parse(*user)
		if err != nil || id == uuid.Nil {
			return errors.New("invalid staff UUID")
		}
		password, err := Password(input)
		if err != nil {
			return err
		}
		return s.ResetStaffPassword(ctx, id, password)
	case "grant-documents", "revoke-documents":
		user := flags.String("user-id", "", "admin UUID")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return errors.New("permission command requires -user-id")
		}
		id, err := uuid.Parse(*user)
		if err != nil || id == uuid.Nil {
			return errors.New("invalid admin UUID")
		}
		return s.DocumentPermission(ctx, id, args[0] == "grant-documents")
	default:
		return errors.New("unknown maintenance command")
	}
}
