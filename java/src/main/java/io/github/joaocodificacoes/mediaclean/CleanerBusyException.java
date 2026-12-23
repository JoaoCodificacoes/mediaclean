package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when every cleaner in the pool stayed busy for the whole acquire
 * timeout. Retry later, or raise the pool size.
 */
public class CleanerBusyException extends MediaCleanException {

    private static final long serialVersionUID = 1L;

    /** @param message what failed */
    public CleanerBusyException(String message) {
        super(message);
    }
}
