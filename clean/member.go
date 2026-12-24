package clean

import (
	"errors"
)

// cleanMember cleans one file that is stored inside an archive (a ZIP member, a
// TAR entry). label names the archive kind in the report, for example "ZIP
// member". A member whose type this package handles is cleaned as a file of its
// own, and its findings are merged into the archive report with the member name
// as location. A member that is of an unsupported type, or that cannot be
// cleaned, is not changed: it is listed under Kept and cleaned is false. Only a
// resource limit, a cancelled context or an internal error returns an error.
func cleanMember(j *job, label, name string, plain []byte) (out []byte, cleaned bool, err error) {
	keep := func(reason string) ([]byte, bool, error) {
		j.keep(KindUnknownBlock, label+" kept without cleaning ("+reason+"): "+reportName(name), 1)
		return nil, false, nil
	}
	out, sub, err := cleanEmbedded(j, plain)
	switch {
	case err == nil:
		mergeMemberReport(j, name, sub.report())
		return out, true, nil
	case errors.Is(err, ErrUnsupported):
		return keep("type not supported")
	case errors.Is(err, ErrMalformed), errors.Is(err, ErrEncrypted):
		return keep("could not be cleaned: " + err.Error())
	default:
		return nil, false, err
	}
}

// cleanEmbedded cleans a file found inside another file. It returns the
// cleaned bytes and the job that cleaned them, whose report says what was
// removed and kept. It returns ErrUnsupported when no cleaner handles the bytes.
func cleanEmbedded(j *job, data []byte) ([]byte, *job, error) {
	format, err := detect(j, data)
	if err != nil {
		return nil, nil, err
	}
	c, err := j.child(format)
	if err != nil {
		return nil, nil, err
	}
	out, err := runFormat(c, data)
	if err != nil {
		return nil, nil, err
	}
	return out, c, nil
}
