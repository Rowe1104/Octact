package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const tipFile = ".audit-tip"

type VerifyOptions struct{ AllowPrunedPrefix bool }
type VerifyReport struct {
	Files, Records, PruneEvents int
	FirstSeq, LastSeq           uint64
	LastHash                    string
}

func checkTip(dir, want string) bool {
	p := filepath.Join(dir, tipFile)
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() != 64 {
		return false
	}
	data, err := os.ReadFile(p)
	return err == nil && string(data) == want
}

func VerifyDir(dir string, opts VerifyOptions) (VerifyReport, error) {
	files, err := listAuditFiles(dir)
	if err != nil {
		return VerifyReport{}, ErrAudit
	}
	return VerifyFiles(files, opts)
}

// VerifyChain checks the complete ordered set, including its local tip.
func VerifyChain(files []string) (VerifyReport, error) {
	return VerifyFiles(files, VerifyOptions{AllowPrunedPrefix: true})
}

func VerifyFiles(files []string, opts VerifyOptions) (VerifyReport, error) {
	return verify(files, opts, nil)
}
func verify(files []string, opts VerifyOptions, visit func(Record)) (VerifyReport, error) {
	var rep VerifyReport
	if len(files) == 0 {
		return rep, ErrAudit
	}
	dir := filepath.Dir(files[0])
	var pruned uint64
	for _, file := range files {
		if filepath.Dir(file) != dir {
			return VerifyReport{}, ErrAudit
		}
		rep.Files++
		_, err := readSegment(file, func(r Record) error {
			if rep.Records == 0 {
				rep.FirstSeq = r.Seq
				if (r.Seq == 1) != (r.PrevHash == GenesisHash) || r.Seq > 1 && !opts.AllowPrunedPrefix {
					return ErrAudit
				}
			} else if r.Seq != rep.LastSeq+1 || r.PrevHash != rep.LastHash {
				return ErrAudit
			}
			if r.Stage == string(StagePrune) {
				n, err := strconv.ParseUint(boundary.FindStringSubmatch(r.RequestID)[1], 10, 64)
				if err != nil || n <= pruned || n >= r.Seq {
					return ErrAudit
				}
				pruned = n
				rep.PruneEvents++
			}
			rep.LastSeq, rep.LastHash = r.Seq, r.Hash
			rep.Records++
			if visit != nil {
				visit(r)
			}
			return nil
		})
		if err != nil {
			return VerifyReport{}, ErrAudit
		}
	}
	if rep.FirstSeq-1 != pruned || !checkTip(dir, rep.LastHash) {
		return VerifyReport{}, ErrAudit
	}
	return rep, nil
}

// Enforcing the exact writer encoding also rejects duplicate, unknown,
// missing and reordered keys, alternate escapes, BOM, CRLF and trailing data.
func readSegment(file string, visit func(Record) error) (Record, error) {
	var last Record
	day, _, ok := parseFileName(filepath.Base(file))
	st, err := os.Lstat(file)
	if !ok || err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return last, ErrAudit
	}
	f, err := os.Open(file)
	if err != nil {
		return last, ErrAudit
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	for {
		b, err := reader.ReadSlice('\n')
		if err == io.EOF && len(b) == 0 {
			return last, nil
		}
		if err != nil {
			return last, ErrAudit
		}
		var r Record
		if json.Unmarshal(b, &r) != nil {
			return last, ErrAudit
		}
		canonical, _ := json.Marshal(r)
		e := Entry{Direction(r.Direction), r.Subject, r.Method, r.RequestID, r.PolicyGeneration, Stage(r.Stage), r.DurationMS, r.Bytes, r.ResultCode}
		if !bytes.Equal(b[:len(b)-1], canonical) || r.Seq == 0 || time.UnixMilli(r.TS).UTC().Format(time.DateOnly) != day || !valid(e, true) || !validAnonSubject(r.Subject) || !validHexHash(r.PrevHash) || digest(r) != r.Hash || visit(r) != nil {
			return last, ErrAudit
		}
		last = r
	}
}
