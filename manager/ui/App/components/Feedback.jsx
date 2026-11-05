import React from "react";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faSpinner} from "@fortawesome/free-solid-svg-icons";

export const Loading = ({label = "Loading…"}) => (
    <p className="text-gray-light">
        <FontAwesomeIcon icon={faSpinner} spin={true} className="mr-2"/>
        {label}
    </p>
);

export const ErrorState = ({message = "Something went wrong."}) => (
    <p className="text-red-light">{message}</p>
);

const Feedback = {Loading, ErrorState};
export default Feedback;
