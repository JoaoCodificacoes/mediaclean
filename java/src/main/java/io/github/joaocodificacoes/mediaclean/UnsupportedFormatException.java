package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when the bytes are not a format the service handles.
 */
public class UnsupportedFormatException extends FileRefusedException {

    private static final long serialVersionUID = 1L;

    /**
     * @param message what failed
     */
    public UnsupportedFormatException(String message) {
        super(message);
    }
}
