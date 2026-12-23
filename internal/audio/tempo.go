// internal/audio/tempo.go

package audio

import (
	"context"
	"encoding/binary"
	"math"
	"math/bits"
	"math/cmplx"
	"strconv"
	"time"
)

const (
	tempoRate   = 11025 // samples per second, enough for drums
	tempoWindow = 512   // samples of one moment, a power of two
	tempoStep   = 128   // samples between two moments
	tempoLength = 2 * time.Minute

	moments = float64(tempoRate) / tempoStep // per second

	slowest, fastest = 70, 180 // beats per minute
	commonTempo      = 125     // decides between a tempo and its double
	weakBeat         = 0.5     // below this there is no steady beat

	quarterSecond = tempoRate / tempoStep / 4            // in moments
	fourBeats     = 4*60*tempoRate/tempoStep/slowest + 3 // at the slowest tempo
)

// tempoBands are the borders in Hz between the ranges that are watched for new sounds.
var tempoBands = []float64{20, 120, 300, 700, 1500, 3000, 5500}

// Tempo returns the beats per minute of a song of this length, or 0 without a steady beat.
// It listens to the middle, because many songs start and end without drums. A fast song
// can come out at half its tempo, as it does for people who count along.
func (t Tools) Tempo(ctx context.Context, path string, length time.Duration) (int, error) {
	start := max(0, (length-tempoLength)/2)
	out, err := run(ctx, t.FFmpeg, "-nostdin", "-v", "error",
		"-ss", seconds(start), "-t", seconds(tempoLength), "-i", path,
		"-map", "0:a:0", "-ac", "1", "-ar", strconv.Itoa(tempoRate), "-f", "f32le", "-")
	if err != nil {
		return 0, err
	}
	samples := make([]float64, len(out)/4)
	for i := range samples {
		samples[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(out[4*i:])))
	}
	return tempo(onsets(samples)), nil
}

func seconds(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', 3, 64) }

// onsets says for every moment how much louder the sound got in any band.
func onsets(samples []float64) []float64 {
	count := (len(samples) - tempoWindow) / tempoStep
	if count < 2 {
		return nil
	}
	rises := make([]float64, count-1)
	bins, fade := make([]complex128, tempoWindow), make([]float64, tempoWindow)
	for i := range fade { // a Hann window, because the cuts would sound like clicks
		fade[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/(tempoWindow-1))
	}
	before, now := make([]float64, len(tempoBands)-1), make([]float64, len(tempoBands)-1)
	for i := range count {
		for j, sample := range samples[i*tempoStep:][:tempoWindow] {
			bins[j] = complex(sample*fade[j], 0)
		}
		transform(bins)
		for band := range now {
			first, last := binOf(tempoBands[band]), binOf(tempoBands[band+1])
			now[band] = 0
			for _, bin := range bins[first:last] {
				now[band] += math.Log1p(200 * cmplx.Abs(bin)) // ears hear ratios, not differences
			}
			now[band] /= float64(last - first)
			if i > 0 {
				rises[i-1] += max(0, now[band]-before[band])
			}
		}
		before, now = now, before
	}
	return peaks(rises)
}

func binOf(hz float64) int { return int(math.Ceil(hz * tempoWindow / tempoRate)) }

// peaks keeps what is above the average of the half second around it.
func peaks(rises []float64) []float64 {
	sums := make([]float64, len(rises)+1)
	for i, rise := range rises {
		sums[i+1] = sums[i] + rise
	}
	out := make([]float64, len(rises))
	for i, rise := range rises {
		first, last := max(0, i-quarterSecond), min(len(rises), i+quarterSecond+1)
		out[i] = max(0, rise-(sums[last]-sums[first])/float64(last-first))
	}
	return out
}

// tempo finds the distance between beats at which the onsets repeat best.
func tempo(onsets []float64) int {
	likeness := repeats(onsets, fourBeats)
	if likeness == nil {
		return 0
	}
	best, found := 0.0, 0.0
	for bpm := float64(slowest); bpm < fastest; bpm += 0.25 {
		score := 0.0
		for _, part := range []struct{ beats, weight float64 }{{1, 1}, {2, 0.8}, {3, 0.4}, {4, 0.8}} {
			whole, rest := math.Modf(part.beats * 60 / bpm * moments)
			score += part.weight * (likeness[int(whole)]*(1-rest) + likeness[int(whole)+1]*rest)
		}
		far := math.Log2(bpm/commonTempo) / 0.9
		if score *= math.Exp(-far * far / 2); score > best {
			best, found = score, bpm
		}
	}
	if best < weakBeat {
		return 0
	}
	return int(math.Round(found))
}

// repeats compares the onsets with themselves some moments later. 1 means identical.
func repeats(onsets []float64, longest int) []float64 {
	if len(onsets) < 2*longest {
		return nil
	}
	mean := 0.0
	for _, onset := range onsets {
		mean += onset / float64(len(onsets))
	}
	likeness := make([]float64, longest)
	for later := range likeness {
		for i := range len(onsets) - later {
			likeness[later] += (onsets[i] - mean) * (onsets[i+later] - mean)
		}
	}
	if likeness[0] < 1e-9 {
		return nil // silence
	}
	for later := len(likeness) - 1; later >= 0; later-- {
		likeness[later] /= likeness[0]
	}
	return likeness
}

// transform is a fast Fourier transform in place. The length is a power of two.
func transform(x []complex128) {
	shift := bits.UintSize - bits.Len(uint(len(x)-1))
	for i := range x {
		if j := int(bits.Reverse(uint(i)) >> shift); i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= len(x); size *= 2 {
		turn := cmplx.Rect(1, -2*math.Pi/float64(size))
		for start := 0; start < len(x); start += size {
			w := complex(1, 0)
			for i := start; i < start+size/2; i++ {
				a, b := x[i], x[i+size/2]*w
				x[i], x[i+size/2] = a+b, a-b
				w *= turn
			}
		}
	}
}
