package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when the time budget ran out. The work was stopped, and the cleaner that
 * ran it was discarded.
 */
public class CleaningTimeoutException extends MediaCleanException {

    private static final long serialVersionUID = 1L;

    /** @param message what failed */
    public CleaningTimeoutException(String message) {
        super(message);
    }

    /**
     * @param message what failed
     * @param cause the underlying error
     */
    public CleaningTimeoutException(String message, Throwable cause) {
        super(message, cause);
    }
}
