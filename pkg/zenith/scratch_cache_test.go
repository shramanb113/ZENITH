package zenith_test

import (
	"context"
	"hash/fnv"
	"strings"
	"sync"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// wordBag is a small semantic embedder that counts the texts it is asked for.
type wordBag struct {
	mu    sync.Mutex
	texts int
}

func (w *wordBag) vector(text string) []float32 {
	v := make([]float32, 32)
	v[0] = 0.1
	for _, f := range strings.Fields(strings.ToLower(text)) {
		h := fnv.New32a()
		h.Write([]byte(strings.Trim(f, ".,?")))
		v[h.Sum32()%32]++
	}
	return v
}

func (w *wordBag) Embed(_ context.Context, text string) ([]float32, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.texts++
	return w.vector(text), nil
}

func (w *wordBag) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i], _ = w.Embed(ctx, t)
	}
	return out, nil
}

func (w *wordBag) Dimensions() int { return 32 }
func (w *wordBag) Name() string    { return "test:wordbag" }

func (w *wordBag) asked() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.texts
}

type mapCache struct{ m sync.Map }

func (c *mapCache) GetEmbedding(key []byte) ([]float32, bool) {
	v, ok := c.m.Load(string(key))
	if !ok {
		return nil, false
	}
	return v.([]float32), true
}

func (c *mapCache) PutEmbedding(key []byte, vec []float32) error {
	c.m.Store(string(key), append([]float32(nil), vec...))
	return nil
}

var scratchDocs = map[string]string{
	"pumps": "The harbour office opens at nine and closes at five on working days throughout the year. " +
		"Visitors sign the book at the front desk and collect a badge before they go any further. " +
		"The drainage pump on the north quay is serviced every second Tuesday by the night shift. " +
		"Parking behind the customs shed is reserved for staff who carry the blue permit card.",
	"cranes": "The gantry crane inspection is booked for the first week of spring by the yard foreman. " +
		"Every cable is measured for wear and the readings are copied into the maintenance ledger. " +
		"A pump for hydraulic fluid is kept in the locker beside the crane operator's cabin. " +
		"Reports older than seven years are sent to the archive in the basement of the office.",
}

// retrieveScratch adds scratchDocs to a new index through base and cache, and
// retrieves twice. It returns the text and how many texts the second call cost.
func retrieveScratch(t *testing.T, base *wordBag, cache *mapCache) (string, int) {
	t.Helper()
	ctx := context.Background()
	cached, err := embedding.NewCachingEmbedder(base, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if cache != nil {
		cached.SetPersistentCache(cache)
	}
	db, err := zenith.Open(":memory:", zenith.WithEmbedder(cached))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddBatch(ctx, scratchDocs); err != nil {
		t.Fatal(err)
	}
	ro := zenith.RetrieveOptions{PassageWords: 20}
	first, err := db.Retrieve(ctx, "when is the drainage pump serviced?", ro)
	if err != nil {
		t.Fatal(err)
	}
	before := base.asked()
	second, err := db.Retrieve(ctx, "when is the drainage pump serviced?", ro)
	if err != nil {
		t.Fatal(err)
	}
	if first.Text == "" || first.Text != second.Text {
		t.Fatalf("asking twice changed the answer:\n%q\n%q", first.Text, second.Text)
	}
	return second.Text, base.asked() - before
}

func TestSentenceVectorsAreCached(t *testing.T) {
	disk := &mapCache{}
	cold := &wordBag{}
	want, again := retrieveScratch(t, cold, disk)
	if cold.asked() == 0 {
		t.Fatal("the model was never asked")
	}
	if again != 0 {
		t.Errorf("asking again embedded %d texts, want 0", again)
	}

	// A new process indexing the same text finds every vector on disk.
	warm := &wordBag{}
	got, _ := retrieveScratch(t, warm, disk)
	if n := warm.asked(); n != 0 {
		t.Errorf("re-indexing unchanged text embedded %d texts, want 0", n)
	}
	if got != want {
		t.Errorf("cached vectors changed the result:\n%q\n%q", want, got)
	}

	// Without a disk cache the sentences are still not embedded twice, and the
	// result is the same.
	plain, again := retrieveScratch(t, &wordBag{}, nil)
	if again != 0 {
		t.Errorf("without a disk cache, asking again embedded %d texts, want 0", again)
	}
	if plain != want {
		t.Errorf("the disk cache changed the result:\n%q\n%q", plain, want)
	}
}
