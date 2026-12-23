package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when the content is encrypted and cannot be checked.
 */
public class EncryptedFileException extends FileRefusedException {

    private static final long serialVersionUID = 1L;

    /**
     * @param message what failed
     */
    public EncryptedFileException(String message) {
        super(message);
    }

    /**
     * @param message what failed
     * @param cause the underlying error
     */
    public EncryptedFileException(String message, Throwable cause) {
        super(message, cause);
    }
}
