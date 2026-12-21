// Package capstore는 캡처 이미지와 영상 클립을 리프레쉬(번호 리셋) 단위 폴더에 보관한다.
//
// 앱을 시작하거나 번호를 리셋하면 다음 캡처부터 새 폴더를 쓴다. 폴더는 그 리프레쉬의 첫 파일을 저장할 때
// 만들고, 이름은 그 첫 저장 시각(예: 20261218_141530)이다. 파일 이름은 캡처 번호다(01.png, 02.mp4).
// 창을 닫아도 파일은 남는다. 마지막으로 쓰거나 리프레쉬가 끝난 지 보관 기간이 지난 폴더는 Cleanup이 지운다.
// 보관 폴더와 보관 기간은 설정 파일(ConfigFileName)로 바꿀 수 있다.
package capstore

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"
)

const (
	// EditDelay는 주석을 고친 뒤 이미지를 다시 쓰기까지 기다리는 시간이다. 그사이 다시 고치면 마지막 상태만 쓴다.
	EditDelay = 800 * time.Millisecond

	sessionTimeLayout = "20060102_150405"
	// maxNameSuffix는 같은 초에 시작한 리프레쉬 폴더 이름 뒤에 붙일 수 있는 가장 큰 번호다.
	maxNameSuffix = 99
	// maxImageAttempts는 다른 프로그램이 파일을 잡고 있어 쓰지 못한 이미지를 다시 예약하는 최대 횟수다.
	maxImageAttempts = 5
	// imageRetryDelay는 쓰지 못한 이미지를 다시 쓰기까지 기다리는 시간이다.
	imageRetryDelay = 2 * time.Second
)

// renameBackoff는 이름 바꾸기가 공유 위반으로 실패했을 때 그 자리에서 다시 시도하기 전 기다리는 시간들이다.
// 탐색기 미리 보기, 백신, 색인 프로그램은 파일을 잠깐 잡았다가 놓는다.
var renameBackoff = []time.Duration{
	10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond,
	80 * time.Millisecond, 160 * time.Millisecond, 320 * time.Millisecond,
}

var (
	// sessionDirRe는 이 앱이 만든 리프레쉬 폴더 이름만 맞춘다. 다른 이름의 폴더는 정리하지 않는다.
	sessionDirRe = regexp.MustCompile(`^\d{8}_\d{6}(_\d+)?$`)
	// itemFileRe는 이 앱이 리프레쉬 폴더에 쓰는 파일(쓰다 남은 .tmp 포함)만 맞춘다. 사용자가 넣은 파일은 지우지 않는다.
	itemFileRe = regexp.MustCompile(`(?i)^\d{2,}\.(png|mp4)(\.tmp)?$`)
)

// ItemFileName은 캡처 번호와 확장자로 리프레쉬 폴더 안의 파일 이름을 만든다. 예: 1, "png" → 01.png
func ItemFileName(id int, ext string) string {
	return fmt.Sprintf("%02d.%s", id, ext)
}

// session은 리프레쉬 하나다. 번호 리셋이나 앱 시작으로 새로 생긴다.
type session struct {
	name string // 첫 저장 시각으로 만든 폴더 이름. 같은 이름의 폴더가 있으면 만들 때 _2, _3을 붙인다
	// dir은 만든 폴더의 경로다. 만들기 전에는 비어 있다. writeMu와 mu를 둘 다 잡고 바꾸므로 둘 중 하나만
	// 잡고 읽어도 된다.
	dir string
}

type imageKey struct {
	sess *session
	id   int
}

type imageJob struct {
	gen      uint64
	export   func() ([]byte, error)
	timer    *time.Timer
	attempts int // 이미 쓰기를 시도한 횟수
}

// Store는 리프레쉬 폴더에 캡처 파일을 쓴다. 모든 메서드는 어느 고루틴에서든 부를 수 있다.
// 잠금 순서는 writeMu → mu다.
type Store struct {
	base string
	now  func() time.Time
	// retryDelay는 쓰지 못한 이미지를 다시 쓰기까지 기다리는 시간이다. 테스트가 줄인다.
	retryDelay time.Duration

	mu       sync.Mutex
	idle     *sync.Cond // inflight가 0이 되면 알린다. mu를 쓴다
	cur      *session
	ended    []*session // 끝났지만 아직 폴더 시각을 갱신하지 않은 리프레쉬
	gen      uint64
	pending  map[imageKey]*imageJob
	inflight int              // 예약에서 꺼내 아직 쓰는 중인 이미지 수
	busy     map[*session]int // 리프레쉬마다 쓰는 중인 이미지 수. 정리가 그 폴더를 건너뛴다
	onError  func(error)
	reported bool

	// writeMu는 폴더 만들기, 파일 쓰기, 정리를 한 번에 하나씩 하게 한다.
	writeMu sync.Mutex
	written map[imageKey]uint64 // 이미지마다 마지막으로 쓴 gen. writeMu로 보호한다
}

// New는 base 아래에 리프레쉬 폴더를 만드는 Store를 만든다. base는 처음 저장할 때 만든다.
func New(base string) *Store {
	s := &Store{
		base:       base,
		now:        time.Now,
		retryDelay: imageRetryDelay,
		pending:    make(map[imageKey]*imageJob),
		busy:       make(map[*session]int),
		written:    make(map[imageKey]uint64),
	}
	s.idle = sync.NewCond(&s.mu)
	return s
}

// Base는 리프레쉬 폴더들을 담는 보관 폴더의 경로를 돌려준다.
func (s *Store) Base() string {
	return s.base
}

// SetOnError는 저장이나 정리가 처음 실패했을 때 부를 함수를 정한다. 같은 실행에서 두 번째 실패부터는
// 로그에만 남긴다. fn은 Store의 작업 고루틴에서 불린다.
func (s *Store) SetOnError(fn func(error)) {
	s.mu.Lock()
	s.onError = fn
	s.mu.Unlock()
}

func (s *Store) report(err error) {
	log.Printf("[capstore] %v", err)
	s.mu.Lock()
	fn := s.onError
	first := !s.reported
	s.reported = true
	s.mu.Unlock()
	if first && fn != nil {
		fn(err)
	}
}

// NewSession은 지금 리프레쉬를 끝낸다. 이후에 저장하는 파일은 새 폴더에 들어간다. 아직 쓰지 않은 이전
// 리프레쉬의 이미지는 원래 폴더에 쓴다. 끝난 리프레쉬의 폴더는 다음 Cleanup이 지금 시각으로 갱신해,
// 오래 열어 둔 리프레쉬도 끝난 뒤 보관 기간 동안 남게 한다.
func (s *Store) NewSession() {
	s.mu.Lock()
	if s.cur != nil {
		s.ended = append(s.ended, s.cur)
	}
	s.cur = nil
	s.mu.Unlock()
}

func (s *Store) currentLocked() *session {
	if s.cur == nil {
		s.cur = &session{name: s.now().Format(sessionTimeLayout)}
	}
	return s.cur
}

// SaveImage는 캡처 id의 PNG를 지금 리프레쉬 폴더에 쓰도록 delay 뒤로 예약한다. 그사이 같은 캡처를 다시
// 예약하면 앞의 예약은 버리고 마지막 export만 쓴다. export는 Store의 작업 고루틴에서 불린다.
func (s *Store) SaveImage(id int, export func() ([]byte, error), delay time.Duration) {
	if export == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := imageKey{sess: s.currentLocked(), id: id}
	s.gen++
	s.scheduleLocked(key, &imageJob{gen: s.gen, export: export}, delay)
}

// scheduleLocked는 job을 key의 예약으로 둔다. 이미 있던 예약은 버린다. mu를 잡고 부른다.
func (s *Store) scheduleLocked(key imageKey, job *imageJob, delay time.Duration) {
	if old := s.pending[key]; old != nil && old.timer != nil {
		old.timer.Stop()
	}
	s.pending[key] = job
	gen := job.gen
	job.timer = time.AfterFunc(delay, func() { s.runImage(key, gen) })
}

// takeImage는 예약이 아직 gen이면 꺼내고 쓰는 중으로 센다.
func (s *Store) takeImage(key imageKey, gen uint64) (*imageJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job := s.pending[key]
	if job == nil || job.gen != gen {
		return nil, false
	}
	delete(s.pending, key)
	s.startLocked(key)
	return job, true
}

func (s *Store) startLocked(key imageKey) {
	s.inflight++
	s.busy[key.sess]++
}

func (s *Store) doneImage(key imageKey) {
	s.mu.Lock()
	s.inflight--
	if s.busy[key.sess]--; s.busy[key.sess] <= 0 {
		delete(s.busy, key.sess)
	}
	if s.inflight == 0 {
		s.idle.Broadcast()
	}
	s.mu.Unlock()
}

func (s *Store) runImage(key imageKey, gen uint64) {
	job, ok := s.takeImage(key, gen)
	if !ok {
		return
	}
	defer s.doneImage(key)
	job.attempts++
	err := s.writeImage(key, job.gen, job.export)
	if err == nil {
		return
	}
	if isTransient(err) && job.attempts < maxImageAttempts {
		log.Printf("[capstore] 캡처 #%d 파일을 다른 프로그램이 쓰고 있어 다시 쓴다: %v", key.id, err)
		s.requeue(key, job)
		return
	}
	s.report(err)
}

// requeue는 쓰지 못한 job을 retryDelay 뒤로 다시 예약한다. 그사이 더 새 예약이 생겼으면 그 예약이 이
// 내용을 대신하므로 다시 예약하지 않는다. 남아 있는 예약이 더 오래된 것이면(그것도 쓰지 못해 다시
// 예약된 경우) job으로 바꾼다.
func (s *Store) requeue(key imageKey, job *imageJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pending[key]; p != nil && p.gen > job.gen {
		return
	}
	s.scheduleLocked(key, job, s.retryDelay)
}

// writeImage는 export가 만든 PNG를 key의 파일에 쓴다. 더 나중 gen을 이미 썼으면 아무것도 하지 않는다.
func (s *Store) writeImage(key imageKey, gen uint64, export func() ([]byte, error)) error {
	// PNG 인코딩은 오래 걸릴 수 있어 writeMu 밖에서 한다.
	data, err := export()
	if err != nil {
		return fmt.Errorf("couldn't make the image for capture #%d: %w", key.id, err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.written[key] > gen {
		return nil // 더 나중에 예약한 내용을 이미 썼다
	}
	dir, err := s.ensureDirLocked(key.sess)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, ItemFileName(key.id, "png"))
	if err := writeFileAtomic(path, data); err != nil {
		return fmt.Errorf("couldn't save capture #%d to %s: %w", key.id, dir, err)
	}
	s.written[key] = gen
	return nil
}

// ImportClip은 녹화를 마친 임시 파일 src를 지금 리프레쉬 폴더로 옮기고 새 경로를 돌려준다.
// 옮기지 못하거나 같은 이름의 파일이 이미 있으면 src를 그대로 두고 오류를 돌려준다.
func (s *Store) ImportClip(id int, src string) (string, error) {
	s.mu.Lock()
	sess := s.currentLocked()
	s.mu.Unlock()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	dir, err := s.ensureDirLocked(sess)
	if err != nil {
		s.report(err)
		return "", err
	}
	dst := filepath.Join(dir, ItemFileName(id, "mp4"))
	// 리셋과 녹화 종료가 거의 같은 때 일어나면 이전 리프레쉬의 번호가 새 폴더로 올 수 있다. 그때 다른
	// 클립을 덮어쓰지 않는다. 같은 폴더에 쓰는 일은 writeMu로 한 번에 하나뿐이다.
	if _, err := os.Lstat(dst); err == nil {
		err = fmt.Errorf("couldn't save clip #%d: %s already exists", id, dst)
		s.report(err)
		return "", err
	}
	if err := moveFile(src, dst); err != nil {
		err = fmt.Errorf("couldn't save clip #%d to %s: %w", id, dir, err)
		s.report(err)
		return "", err
	}
	return dst, nil
}

// ensureDirLocked는 리프레쉬 폴더를 처음 쓸 때 만든다. 사용자가 그 폴더를 지웠으면 다시 만든다.
// writeMu를 잡고 부른다.
func (s *Store) ensureDirLocked(sess *session) (string, error) {
	if sess.dir != "" {
		if _, err := os.Stat(sess.dir); err == nil {
			return sess.dir, nil
		}
		if err := os.MkdirAll(sess.dir, 0o755); err != nil {
			return "", fmt.Errorf("couldn't create the folder %s again: %w", sess.dir, err)
		}
		return sess.dir, nil
	}
	if err := os.MkdirAll(s.base, 0o755); err != nil {
		return "", fmt.Errorf("couldn't create the captures folder %s: %w", s.base, err)
	}
	for i := 1; i <= maxNameSuffix; i++ {
		name := sess.name
		if i > 1 {
			name = fmt.Sprintf("%s_%d", sess.name, i)
		}
		p := filepath.Join(s.base, name)
		err := os.Mkdir(p, 0o755)
		if err == nil {
			s.mu.Lock()
			sess.dir = p
			s.mu.Unlock()
			return p, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("couldn't create the folder %s: %w", p, err)
		}
	}
	return "", fmt.Errorf("couldn't create a new folder for %s in %s", sess.name, s.base)
}

// Flush는 예약한 이미지를 바로 쓰고, 쓰는 중인 것까지 끝나기를 timeout만큼 기다린 뒤 끝난 리프레쉬의
// 폴더 시각을 갱신한다. 앱을 끝낼 때 NewSession 다음에 부르면 지금 리프레쉬도 끝난 것으로 남는다.
// 시간 안에 다 썼으면 true를 돌려준다.
func (s *Store) Flush(timeout time.Duration) bool {
	type item struct {
		key imageKey
		job *imageJob
	}
	s.mu.Lock()
	items := make([]item, 0, len(s.pending))
	for key, job := range s.pending {
		if job.timer != nil {
			job.timer.Stop()
		}
		items = append(items, item{key: key, job: job})
		delete(s.pending, key)
		s.startLocked(key)
	}
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		for _, it := range items {
			if err := s.writeImage(it.key, it.job.gen, it.job.export); err != nil {
				s.report(err)
			}
			s.doneImage(it.key)
		}
		s.mu.Lock()
		for s.inflight > 0 {
			s.idle.Wait()
		}
		s.mu.Unlock()
		s.writeMu.Lock()
		s.touchEndedLocked()
		s.writeMu.Unlock()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		log.Printf("[capstore] 저장할 캡처를 %v 안에 다 쓰지 못했다", timeout)
		return false
	}
}

// touchEndedLocked는 끝난 리프레쉬의 폴더 수정 시각을 지금으로 바꾼다. 보관 기간은 리프레쉬가 끝난
// 때부터 센다. writeMu를 잡고 부른다.
func (s *Store) touchEndedLocked() {
	s.mu.Lock()
	ended := s.ended
	s.ended = nil
	s.mu.Unlock()
	now := s.now()
	for _, sess := range ended {
		if sess.dir == "" {
			continue
		}
		if err := os.Chtimes(sess.dir, now, now); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("[capstore] 끝난 리프레쉬 폴더의 시각을 바꾸지 못했다(%s): %v", sess.dir, err)
		}
	}
}

// FolderToOpen은 사용자에게 열어 줄 폴더를 돌려준다. 지금 리프레쉬 폴더가 있으면 그 폴더, 없으면 보관 폴더다.
// 보관 폴더가 없으면 만든다. 파일 쓰기를 기다리지 않으므로 UI 스레드에서 불러도 된다.
func (s *Store) FolderToOpen() (string, error) {
	s.mu.Lock()
	dir := ""
	if s.cur != nil {
		dir = s.cur.dir
	}
	s.mu.Unlock()
	if dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir, nil
		}
	}
	if err := os.MkdirAll(s.base, 0o755); err != nil {
		return "", fmt.Errorf("couldn't create the captures folder %s: %w", s.base, err)
	}
	return s.base, nil
}

// Cleanup은 마지막으로 쓰거나 리프레쉬가 끝난 지 maxAge가 지난 리프레쉬 폴더를 지우고, 지운 폴더 수를
// 돌려준다. 지금 리프레쉬 폴더와 아직 쓸 이미지가 남은 폴더는 건너뛴다. 이 앱이 쓴 파일만 지우므로,
// 사용자가 넣은 파일이 있는 폴더는 그 파일과 함께 남는다. maxAge가 0 이하이면 끝난 리프레쉬의 폴더
// 시각만 갱신하고 아무것도 지우지 않는다.
func (s *Store) Cleanup(maxAge time.Duration) int {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.touchEndedLocked()
	if maxAge <= 0 {
		return 0
	}

	entries, err := os.ReadDir(s.base)
	if err != nil {
		return 0 // 보관 폴더가 아직 없으면 정리할 것도 없다
	}
	keep := map[string]bool{}
	s.mu.Lock()
	if s.cur != nil && s.cur.dir != "" {
		keep[s.cur.dir] = true
	}
	for key := range s.pending {
		if key.sess.dir != "" {
			keep[key.sess.dir] = true
		}
	}
	for sess := range s.busy {
		if sess.dir != "" {
			keep[sess.dir] = true
		}
	}
	s.mu.Unlock()

	cutoff := s.now().Add(-maxAge)
	removed := 0
	for _, e := range entries {
		if !e.IsDir() || !sessionDirRe.MatchString(e.Name()) {
			continue
		}
		dir := filepath.Join(s.base, e.Name())
		if keep[dir] {
			continue
		}
		newest, ok := newestModTime(dir)
		if !ok || newest.After(cutoff) {
			continue
		}
		if removeSessionDir(dir) {
			removed++
		}
	}
	if removed > 0 {
		log.Printf("[capstore] %v 넘게 쓰지 않은 리프레쉬 폴더 %d개를 지웠다", maxAge, removed)
	}
	return removed
}

// newestModTime은 폴더와 그 안의 항목 가운데 가장 최근 수정 시각을 돌려준다.
func newestModTime(dir string) (time.Time, bool) {
	st, err := os.Stat(dir)
	if err != nil {
		return time.Time{}, false
	}
	newest := st.ModTime()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}, false
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return time.Time{}, false
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest, true
}

// removeSessionDir는 리프레쉬 폴더에서 이 앱이 쓴 파일을 지우고, 폴더가 비면 폴더도 지운다.
// 폴더까지 지웠으면 true를 돌려준다.
func removeSessionDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !itemFileRe.MatchString(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("[capstore] 오래된 캡처 파일을 지우지 못했다(%s): %v", p, err)
		}
	}
	if err := os.Remove(dir); err != nil {
		log.Printf("[capstore] 오래된 리프레쉬 폴더를 지우지 못했다(%s): %v", dir, err)
		return false
	}
	return true
}

// Windows 오류 번호. 다른 프로그램이 파일을 잡고 있을 때 이름 바꾸기와 덮어쓰기가 이 오류로 실패한다.
const (
	errAccessDenied     = syscall.Errno(5)
	errSharingViolation = syscall.Errno(32)
	errLockViolation    = syscall.Errno(33)
)

// isTransient는 err가 다른 프로그램이 파일을 잠깐 잡고 있어서 난 오류인지 알려 준다.
func isTransient(err error) bool {
	return errors.Is(err, errAccessDenied) || errors.Is(err, errSharingViolation) || errors.Is(err, errLockViolation)
}

// renameWithRetry는 공유 위반으로 실패한 이름 바꾸기를 renameBackoff 간격으로 다시 시도한다.
func renameWithRetry(from, to string) error {
	err := os.Rename(from, to)
	for _, wait := range renameBackoff {
		if err == nil || !isTransient(err) {
			return err
		}
		time.Sleep(wait)
		err = os.Rename(from, to)
	}
	return err
}

// writeFileAtomic은 임시 파일에 다 쓴 뒤 이름을 바꿔, 쓰다 끊겨도 이전 파일이 깨지지 않게 한다.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := renameWithRetry(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// moveFile은 src를 dst로 옮긴다. 드라이브가 달라 이름을 바꿀 수 없으면 복사한 뒤 src를 지운다.
func moveFile(src, dst string) error {
	renameErr := renameWithRetry(src, dst)
	if renameErr == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		return fmt.Errorf("%v (copy: %v)", renameErr, err)
	}
	if err := os.Remove(src); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("[capstore] 옮긴 뒤 임시 녹화 파일을 지우지 못했다(%s): %v", src, err)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := renameWithRetry(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
