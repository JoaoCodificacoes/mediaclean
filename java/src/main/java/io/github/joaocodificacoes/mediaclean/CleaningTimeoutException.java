package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when the service did not finish within the time budget.
 */
public class CleaningTimeoutException extends MediaCleanException {

    private static final long serialVersionUID = 1L;

    /**
     * @param message what failed
     */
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
