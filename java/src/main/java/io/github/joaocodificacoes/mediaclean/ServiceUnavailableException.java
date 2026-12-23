package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when the service is busy, unreachable or gave an unexpected answer.
 */
public class ServiceUnavailableException extends MediaCleanException {

    private static final long serialVersionUID = 1L;

    /**
     * @param message what failed
     */
    public ServiceUnavailableException(String message) {
        super(message);
    }

    /**
     * @param message what failed
     * @param cause the underlying error
     */
    public ServiceUnavailableException(String message, Throwable cause) {
        super(message, cause);
    }
}
