import Panel from "./Panel";
import React from "react";
import * as ReactDom from "react-dom";

const modalRoot = document.getElementById('modal-root');

const Modal = ({title, content, isOpen, actions = null}) => {

    return ReactDom.createPortal((isOpen &&
        <div className="relative z-40">
            {/* The overlay scrolls, not the page behind it: a form with this many options is
                taller than a short window, and its Save button must stay reachable. */}
            <div className="bg-black bg-opacity-75 fixed top-0 left-0 z-10 w-full h-full overflow-y-auto">
                <Panel
                    title={title}
                    className="w-full md:w-1/2 xl:w-1/3 mx-auto mt-6 mb-10"
                    content={content}
                    actions={actions}
                />
            </div>
        </div>), modalRoot)
}

export default Modal;