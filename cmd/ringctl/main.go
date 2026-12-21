// Command ringctl is the offline toolbox for the consistent hashing ring:
// visualise a ring, route keys, simulate churn, benchmark lookups and probe
// hash functions.
package main

import (
	"flag"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	ring "github.com/arnavsharma990/consistent-hash-ring"
)

// Injected at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `ringctl - consistent hashing toolbox

Usage:
  ringctl <command> [flags]

Commands:
  demo       Visualise a ring as an ASCII strip with load statistics
  get        Route a key to its primary and replicas
  simulate   Measure key movement for an add or remove operation
  bench      Micro-benchmark ring lookups
  hash       Hash a key with a chosen hash function
  version    Print the version
  help       Show this help

Run "ringctl <command> -h" for command flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "demo":
		err = runDemo(args)
	case "get":
		err = runGet(args)
	case "simulate":
		err = runSimulate(args)
	case "bench":
		err = runBench(args)
	case "hash":
		err = runHash(args)
	case "version", "-version", "--version":
		fmt.Printf("ringctl %s\n", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

/* -------------------------------------------------------------------------- */
/* Shared helpers                                                              */
/* -------------------------------------------------------------------------- */

func splitCSV(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseWeights(raw string) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := splitCSV(raw)
	weights := make([]int, len(parts))
	for i, part := range parts {
		w, err := strconv.Atoi(part)
		if err != nil || w < 1 {
			return nil, fmt.Errorf("invalid weight %q", part)
		}
		weights[i] = w
	}
	return weights, nil
}

func buildRing(nodes []string, weights []int, replicas int) (*ring.Ring, error) {
	if len(nodes) == 0 {
		return nil, fmt.Errorf("at least one node is required")
	}
	if len(weights) != 0 && len(weights) != len(nodes) {
		return nil, fmt.Errorf("%d weights for %d nodes", len(weights), len(nodes))
	}
	r := ring.NewRing(replicas)
	for i, node := range nodes {
		weight := 1
		if len(weights) > 0 {
			weight = weights[i]
		}
		r.AddWeightedNode(node, weight)
	}
	return r, nil
}

func nodeSymbols(r *ring.Ring) (map[string]rune, []string) {
	nodes := r.Nodes()
	symbols := make(map[string]rune, len(nodes))
	legend := make([]string, 0, len(nodes))
	for i, node := range nodes {
		symbol := rune('A' + i%26)
		if i >= 26 {
			symbol = rune('a' + (i-26)%26)
		}
		symbols[node] = symbol
		legend = append(legend, fmt.Sprintf("%c %s", symbol, node))
	}
	return symbols, legend
}

// ownerAt resolves the node owning a ring fraction using the sorted points.
func ownerAt(r *ring.Ring, fraction float64) string {
	points := r.Points()
	if len(points) == 0 {
		return ""
	}
	pos := fraction * math.Ldexp(1, 64)
	if pos >= math.Ldexp(1, 64) {
		pos = math.Ldexp(1, 64) - 1
	}
	target := uint64(pos)
	idx := sort.Search(len(points), func(i int) bool { return points[i].Hash >= target })
	if idx == len(points) {
		idx = 0
	}
	return points[idx].Node
}

// ringStrip renders the ring as a proportional ASCII strip.
func ringStrip(r *ring.Ring, width int) string {
	if r.Vnodes() == 0 {
		return strings.Repeat("·", width)
	}
	symbols, _ := nodeSymbols(r)
	var b strings.Builder
	for i := 0; i < width; i++ {
		fraction := (float64(i) + 0.5) / float64(width)
		node := ownerAt(r, fraction)
		if sym, ok := symbols[node]; ok {
			b.WriteRune(sym)
		} else {
			b.WriteRune('?')
		}
	}
	return b.String()
}

func printHeader(r *ring.Ring) {
	cfg := r.Config()
	fmt.Printf("RingMesh · consistent hashing\n")
	fmt.Printf("hasher %s · %d replicas · %d nodes · %d virtual nodes\n\n",
		cfg.Hasher, cfg.Replicas, cfg.Nodes, cfg.Vnodes)
}

/* -------------------------------------------------------------------------- */
/* ringctl demo                                                               */
/* -------------------------------------------------------------------------- */

func runDemo(args []string) error {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	nodesFlag := fs.String("nodes", "cache-a,cache-b,cache-c,cache-d,cache-e", "comma-separated node ids")
	weightsFlag := fs.String("weights", "", "comma-separated weights matching -nodes")
	replicas := fs.Int("replicas", 150, "virtual nodes per unit of weight")
	keys := fs.Int("keys", 100000, "keys to sample for the empirical distribution")
	width := fs.Int("width", 90, "ASCII strip width")
	if err := fs.Parse(args); err != nil {
		return err
	}
	weights, err := parseWeights(*weightsFlag)
	if err != nil {
		return err
	}
	r, err := buildRing(splitCSV(*nodesFlag), weights, *replicas)
	if err != nil {
		return err
	}

	printHeader(r)
	strip := ringStrip(r, *width)
	border := strings.Repeat("─", len(strip)+2)
	fmt.Printf("Ring (unrolled clockwise, %d%% of the circle):\n", 100)
	fmt.Printf("┌%s┐\n│ %s │\n└%s┘\n\n", border, strip, border)

	_, legend := nodeSymbols(r)
	fmt.Println(strings.Join(legend, "   "))
	fmt.Println()

	arc := r.ArcDistribution()
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NODE\tWEIGHT\tVNODES\tARC SHARE\tIDEAL\tΔ")
	for _, load := range arc.Nodes {
		fmt.Fprintf(w, "%s\t%d\t%d\t%.2f%%\t%.2f%%\t%+.2f pp\n",
			load.Node, load.Weight, load.Vnodes, load.Arc*100, load.Ideal*100, load.Error*100)
	}
	_ = w.Flush()
	fmt.Printf("\nBalance score %.1f/100 · entropy %.4f · max deviation %.2f pp\n\n",
		arc.BalanceScore, arc.Entropy, arc.MaxDeviation*100)

	sample := r.SampleDistribution(*keys)
	fmt.Printf("Empirical distribution over %s sampled keys:\n", comma(*keys))
	w = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NODE\tKEYS\tSHARE\tIDEAL\tΔ")
	for _, load := range sample.Nodes {
		fmt.Fprintf(w, "%s\t%s\t%.2f%%\t%.2f%%\t%+.2f pp\n",
			load.Node, comma(int(load.Keys)), load.Share*100, load.Ideal*100, load.Error*100)
	}
	_ = w.Flush()
	fmt.Printf("\nχ² %.1f (dof %d) · std dev %.2f pp\n", sample.ChiSquare, sample.DOF, sample.StdDev*100)
	return nil
}

/* -------------------------------------------------------------------------- */
/* ringctl get                                                                */
/* -------------------------------------------------------------------------- */

func runGet(args []string) error {
	fs := flag.NewFlagSet("get", flag.ExitOnError)
	nodesFlag := fs.String("nodes", "cache-a,cache-b,cache-c", "comma-separated node ids")
	weightsFlag := fs.String("weights", "", "comma-separated weights matching -nodes")
	replicas := fs.Int("replicas", 150, "virtual nodes per unit of weight")
	key := fs.String("key", "user:42", "key to route")
	n := fs.Int("n", 3, "number of replicas to list")
	if err := fs.Parse(args); err != nil {
		return err
	}
	weights, err := parseWeights(*weightsFlag)
	if err != nil {
		return err
	}
	r, err := buildRing(splitCSV(*nodesFlag), weights, *replicas)
	if err != nil {
		return err
	}

	loc, ok := r.Locate(*key)
	if !ok {
		return fmt.Errorf("ring is empty")
	}
	replicasFor := r.GetN(*key, *n)

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "key\t%s\n", *key)
	fmt.Fprintf(w, "key hash\t%#016x\n", loc.KeyHash)
	fmt.Fprintf(w, "ring position\t%.4f%%\n", loc.KeyFraction*100)
	fmt.Fprintf(w, "primary\t%s\n", loc.Node)
	fmt.Fprintf(w, "replicas\t%s\n", strings.Join(replicasFor, ", "))
	fmt.Fprintf(w, "vnode index\t%d of %d\n", loc.VnodeIndex, r.Vnodes())
	_ = w.Flush()
	return nil
}

/* -------------------------------------------------------------------------- */
/* ringctl simulate                                                           */
/* -------------------------------------------------------------------------- */

func runSimulate(args []string) error {
	fs := flag.NewFlagSet("simulate", flag.ExitOnError)
	nodesFlag := fs.String("nodes", "cache-a,cache-b,cache-c,cache-d,cache-e", "comma-separated node ids")
	weightsFlag := fs.String("weights", "", "comma-separated weights matching -nodes")
	replicas := fs.Int("replicas", 150, "virtual nodes per unit of weight")
	keys := fs.Int("keys", 100000, "keys to sample")
	add := fs.String("add", "", "node to add")
	remove := fs.String("remove", "", "node to remove")
	weight := fs.Int("weight", 1, "weight of the added node")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*add == "") == (*remove == "") {
		return fmt.Errorf("pass exactly one of -add or -remove")
	}
	weights, err := parseWeights(*weightsFlag)
	if err != nil {
		return err
	}
	before, err := buildRing(splitCSV(*nodesFlag), weights, *replicas)
	if err != nil {
		return err
	}

	after := before.Clone()
	var action string
	if *add != "" {
		if before.HasNode(*add) {
			return fmt.Errorf("node %q is already on the ring", *add)
		}
		after.AddWeightedNode(*add, *weight)
		action = fmt.Sprintf("Adding %s (weight %d)", *add, *weight)
	} else {
		if !before.HasNode(*remove) {
			return fmt.Errorf("node %q is not on the ring", *remove)
		}
		after.RemoveNode(*remove)
		action = fmt.Sprintf("Removing %s", *remove)
	}

	keyList := make([]string, *keys)
	for i := range keyList {
		keyList[i] = "simulation:" + strconv.Itoa(i)
	}
	report := ring.MeasureChurn(before, after, keyList)
	balanceBefore := before.ArcDistribution().BalanceScore
	balanceAfter := after.ArcDistribution().BalanceScore

	fmt.Printf("%s\n\n", action)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "keys sampled\t%s\n", comma(report.Keys))
	fmt.Fprintf(w, "keys moved\t%s (%.2f%%)\n", comma(report.Moved), report.Movement*100)
	fmt.Fprintf(w, "keys stayed\t%s\n", comma(report.Stayed))
	fmt.Fprintf(w, "expected movement\t%.2f%%\n", report.Theoretical*100)
	fmt.Fprintf(w, "balance\t%.1f → %.1f\n", balanceBefore, balanceAfter)
	_ = w.Flush()

	if len(report.PerNode) > 0 {
		ids := make([]string, 0, len(report.PerNode))
		for id := range report.PerNode {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		fmt.Println("\nPer-node movement:")
		w = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NODE\tLOST\tGAINED")
		for _, id := range ids {
			mv := report.PerNode[id]
			fmt.Fprintf(w, "%s\t%s\t%s\n", id, comma(int(mv.Lost)), comma(int(mv.Gained)))
		}
		_ = w.Flush()
	}
	return nil
}

/* -------------------------------------------------------------------------- */
/* ringctl bench                                                              */
/* -------------------------------------------------------------------------- */

func runBench(args []string) error {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	nodesFlag := fs.String("nodes", "cache-a,cache-b,cache-c,cache-d,cache-e", "comma-separated node ids")
	replicas := fs.Int("replicas", 150, "virtual nodes per unit of weight")
	iters := fs.Int("iters", 1000000, "iterations per benchmark")
	if err := fs.Parse(args); err != nil {
		return err
	}
	r, err := buildRing(splitCSV(*nodesFlag), nil, *replicas)
	if err != nil {
		return err
	}

	var sink string
	start := time.Now()
	for i := 0; i < *iters; i++ {
		sink, _ = r.Get("bench:key:" + strconv.Itoa(i))
	}
	getElapsed := time.Since(start)

	start = time.Now()
	for i := 0; i < *iters; i++ {
		sink = strings.Join(r.GetN("bench:key:"+strconv.Itoa(i), 3), "")
	}
	getNElapsed := time.Since(start)
	if sink == "\x00unreachable" {
		fmt.Println()
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "BENCHMARK\tITERS\tTIME/OP\tOPS/SEC")
	fmt.Fprintf(w, "Get\t%s\t%.1f ns\t%s\n", comma(*iters),
		float64(getElapsed.Nanoseconds())/float64(*iters), comma(int(float64(*iters)/(getElapsed.Seconds()))))
	fmt.Fprintf(w, "GetN(3)\t%s\t%.1f ns\t%s\n", comma(*iters),
		float64(getNElapsed.Nanoseconds())/float64(*iters), comma(int(float64(*iters)/(getNElapsed.Seconds()))))
	_ = w.Flush()
	fmt.Printf("\nring: %d nodes · %d vnodes · hasher %s\n", r.Len(), r.Vnodes(), r.HasherName())
	return nil
}

/* -------------------------------------------------------------------------- */
/* ringctl hash                                                               */
/* -------------------------------------------------------------------------- */

func runHash(args []string) error {
	fs := flag.NewFlagSet("hash", flag.ExitOnError)
	hasherName := fs.String("hasher", "sha256", "hash function: sha256, fnv1a, murmur3 or ketama")
	if err := fs.Parse(args); err != nil {
		return err
	}
	key := strings.Join(fs.Args(), " ")
	if key == "" {
		return fmt.Errorf("pass a key to hash, e.g. ringctl hash user:42")
	}

	var hasher ring.Hasher
	switch strings.ToLower(*hasherName) {
	case "sha256", "sha-256":
		hasher = ring.SHA256{}
	case "fnv1a", "fnv":
		hasher = ring.FNV1a{}
	case "murmur3", "murmur":
		hasher = ring.Murmur3{}
	case "ketama", "md5":
		hasher = ring.Ketama{}
	default:
		return fmt.Errorf("unknown hasher %q (want sha256, fnv1a, murmur3 or ketama)", *hasherName)
	}

	h := hasher.Sum64(key)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "hasher\t%s\n", hasher.Name())
	fmt.Fprintf(w, "key\t%s\n", key)
	fmt.Fprintf(w, "hash (decimal)\t%d\n", h)
	fmt.Fprintf(w, "hash (hex)\t%#016x\n", h)
	fmt.Fprintf(w, "ring position\t%.6f%%\n", ring.HashFraction(h)*100)
	_ = w.Flush()
	return nil
}

/* -------------------------------------------------------------------------- */
/* Formatting                                                                 */
/* -------------------------------------------------------------------------- */

// comma formats an integer with thousands separators.
func comma(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
