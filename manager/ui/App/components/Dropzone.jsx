import React, {useRef, useState} from "react";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faFileArchive, faUpload} from "@fortawesome/free-solid-svg-icons";

const Dropzone = ({file, onFile, accept = ".zip", disabled = false}) => {
    const input = useRef(null);
    const [over, setOver] = useState(false);

    const take = incoming => {
        if (disabled) {
            return;
        }
        const next = incoming?.[0];
        if (next) {
            onFile(next);
        }
    };

    return (
        <div
            className={`border-2 border-dashed p-6 text-center ${over ? "border-orange bg-gray-medium" : "border-gray-light"} ${disabled ? "opacity-50 cursor-not-allowed" : "cursor-pointer"}`}
            onClick={() => !disabled && input.current?.click()}
            onDragOver={event => {
                event.preventDefault();
                if (!disabled) {
                    setOver(true);
                }
            }}
            onDragLeave={() => setOver(false)}
            onDrop={event => {
                event.preventDefault();
                setOver(false);
                take(event.dataTransfer.files);
            }}>
            <input ref={input} type="file" accept={accept} className="hidden" disabled={disabled}
                   onChange={event => take(event.target.files)}/>
            <FontAwesomeIcon icon={file ? faFileArchive : faUpload} className="text-2xl text-orange mb-3"/>
            {file ? (
                <>
                    <p className="text-dirty-white">{file.name}</p>
                    <p className="hint">{(file.size / (1 << 20)).toFixed(1)} MB · click to replace</p>
                </>
            ) : (
                <>
                    <p className="text-dirty-white">Drop a Factorio save here</p>
                    <p className="hint">or click to choose a .zip world</p>
                </>
            )}
        </div>
    );
};

export default Dropzone;
