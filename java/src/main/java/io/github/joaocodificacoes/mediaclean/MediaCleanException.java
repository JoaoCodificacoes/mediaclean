package io.github.joaocodificacoes.mediaclean;

/**
 * Base class of every failure from {@link MediaClean}. Messages say what failed,
 * never the bytes of the file.
 */
public class MediaCleanException extends RuntimeException {

    private static final long serialVersionUID = 1L;

    /** @param message what failed */
    public MediaCleanException(String message) {
        super(message);
    }

    /**
     * @param message what failed
     * @param cause the underlying error
     */
    public MediaCleanException(String message, Throwable cause) {
        super(message, cause);
    }
}
