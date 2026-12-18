import java.util.Arrays;

/**
 * Immutable integer array used as the runtime representation of Funny int[].
 * Updates allocate a new instance; the original value is never modified.
 */
public final class ImmutableIntArray {
    private final int[] data;

    private ImmutableIntArray(int[] data) {
        this.data = data;
    }

    public int length() {
        return data.length;
    }

    public int get(int idx) {
        if (idx < 0 || idx >= data.length) {
            throw new ArrayIndexOutOfBoundsException("index " + idx + " length " + data.length);
        }
        return data[idx];
    }

    public ImmutableIntArray with(int idx, int value) {
        if (idx < 0) {
            throw new ArrayIndexOutOfBoundsException("index " + idx);
        }
        long requested = (long) idx + 1L;
        if (requested > Integer.MAX_VALUE) {
            throw new ArrayIndexOutOfBoundsException("index " + idx);
        }
        int newLength = Math.max(data.length, (int) requested);
        int[] copy = Arrays.copyOf(data, newLength);
        copy[idx] = value;
        return new ImmutableIntArray(copy);
    }

    public static ImmutableIntArray of(int... elems) {
        if (elems == null) {
            return new ImmutableIntArray(new int[0]);
        }
        return new ImmutableIntArray(Arrays.copyOf(elems, elems.length));
    }

    public static ImmutableIntArray copyOf(int[] src) {
        if (src == null) {
            return new ImmutableIntArray(new int[0]);
        }
        return new ImmutableIntArray(Arrays.copyOf(src, src.length));
    }
}
